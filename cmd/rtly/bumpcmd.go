package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/starlark"
	"github.com/rattlery/rtly/internal/swap"
	"golang.org/x/mod/semver"
)

const (
	cmdBump   = "bump"
	bumpPatch = "patch"
	bumpMinor = "minor"
	bumpMajor = "major"
	bumpMode  = 0o600
)

var (
	errNoVersion  = errors.New("no version in rattlery.json or MODULE.bazel here: run rtly init")
	errNoPackage  = errors.New("there is no package here: run rtly bump in a package's folder")
	errNotOneJSON = errors.New("rattlery.json is not a JSON object")
	errNotText    = errors.New(`version in rattlery.json is not text such as "1.2.0"`)
	errTwice      = errors.New("rattlery.json states version or cache_key twice")

	errUnsureModule = errors.New("cannot tell which version MODULE.bazel states, so nothing is " +
		`changed: state it as version = "1.2.0" in one module() call`)
)

func bumpDoc() doc {
	return doc{
		name:    cmdBump,
		args:    "<patch|minor|major|version> [--json] [--offline]",
		need:    "patch, minor, major or a version such as 1.2.0",
		summary: "raise the version in rattlery.json and MODULE.bazel",
		examples: []string{
			"rtly bump patch",
			"rtly bump minor",
			"rtly bump 2.0.0-rc.1",
		},
		exits: []int{0, 1, 2},
		notes: "Writes the new version to every file in this folder that holds it, keeps their layout " +
			"and prints the tag command. Both files change or neither. patch, minor and major finish a " +
			"pre-release as semver orders it: a patch of 1.2.0-rc.1 is 1.2.0. When the source states " +
			"weaker contracts than the published patch release before it, it warns and names a better version." +
			"\n\n" + jsonNote(),
		hub: true,
	}
}

type versionFile struct {
	manifest        *manifest.Manifest
	name, held, pkg string
	was             []byte
	version, key    [2]int
}

type splice struct {
	text string
	at   [2]int
}

func bumpCmd(ctx context.Context, deps env, args []string) error {
	module, err := moduleVersionFile()
	if err != nil {
		return err
	}

	stated, err := manifestVersionFile()
	if err != nil {
		return err
	}

	old := stated.held
	if newerVersion(module.held, old) || old == "" {
		old = module.held
	}

	if old == "" {
		return noVersion(ctx, &module, &stated)
	}

	next, err := nextVersion(old, args[0])
	if err != nil {
		return err
	}

	files := slices.DeleteFunc([]versionFile{module, stated}, func(file versionFile) bool {
		return file.held == ""
	})

	err = writeVersions(files, next)
	if err != nil {
		return err
	}

	sayBumped(ctx, deps, files, old, next)
	warn(deps, leftBehind(old))

	compareBumped(ctx, deps, stated.pkg, next)

	return nil
}

// noVersion points from a folder of package folders to those.
func noVersion(ctx context.Context, module, stated *versionFile) error {
	if module.was == nil && stated.was == nil {
		below, err := sourceFolders(ctx, ".")
		if err == nil && (len(below) > 0 || holdsProjects(ctx)) {
			return errNoPackage
		}
	}

	return errNoVersion
}

// holdsProjects tells a folder that only holds Bazel projects from one that is one.
func holdsProjects(ctx context.Context) bool {
	if bazel.IsProject(".") {
		return false
	}

	files, err := repoFiles(ctx, ".")

	return err == nil && slices.ContainsFunc(files, func(file string) bool {
		return path.Base(file) == moduleFile
	})
}

func compareBumped(ctx context.Context, deps env, pkg, next string) {
	if agent.Offline() {
		say.Printf(
			deps.errlog.Writer(),
			"rtly: offline, not compared with the published version.\n",
		)

		return
	}

	if planned := claims.SourceClaims("."); planned != nil && pkg != "" {
		refused := limitOf(".", claims.Warnings(".")).libraries()
		warn(deps, weakerThanEarlier(ctx, deps, pkg, next)(planned, refused))
	}
}

func sayBumped(ctx context.Context, deps env, files []versionFile, old, next string) {
	if !newerVersion(next, old) {
		warn(deps, []string{next + " is not newer than " + old})
	}

	names := make([]string, len(files))
	for idx, file := range files {
		names[idx] = file.name

		if file.held != old {
			say.Printf(deps.stdout, "%s said %s: counted from %s.\n", file.name, file.held, old)
		}
	}

	tag := initman.TagPrefix(".") + "v" + next

	deps.put("old", old)
	deps.put(cmdVersion, next)
	deps.put("files", names)
	deps.put("tag", tag)

	say.Printf(deps.stdout, "%s -> %s in %s\n", old, next, strings.Join(names, " and "))

	_, err := pack.Git(ctx, ".", "rev-parse", "--git-dir")
	if err == nil {
		sayTagCommands(deps.stdout, runtime.GOOS, tag)
	}
}

// Windows PowerShell 5.1 has no &&.
func sayTagCommands(out io.Writer, goos, tag string) {
	if goos == osWindows {
		say.Printf(out, "Commit, then run:\n  git tag %s\n  git push origin %s\n", tag, tag)

		return
	}

	say.Printf(out, "Commit, then run: git tag %s && git push origin %s\n", tag, tag)
}

// leftBehind names the other settings files here that still state old.
func leftBehind(old string) []string {
	entries, err := os.ReadDir(".")
	if err != nil {
		return nil
	}

	states := regexp.MustCompile(`(?m)^\s*"?version"?\s*[=:]\s*"` + regexp.QuoteMeta(old) + `"`)

	var names []string

	for _, entry := range entries {
		name := entry.Name()
		ext := filepath.Ext(name)

		if name == pack.ManifestFile || !entry.Type().IsRegular() ||
			(ext != ".toml" && ext != ".json") {
			continue
		}

		raw, err := os.ReadFile(name) //nolint:gosec // files of the project folder
		if err == nil && states.Match(raw) {
			names = append(names, name)
		}
	}

	if len(names) == 0 {
		return nil
	}

	return []string{"rtly bump does not change " + strings.Join(names, " or ") +
		", which still says " + old}
}

func readVersionFile(name string) (versionFile, error) {
	out := versionFile{
		manifest: nil, name: name, held: "", pkg: "", was: nil, version: [2]int{}, key: [2]int{},
	}

	raw, err := os.ReadFile(name) //nolint:gosec // fixed names in the project folder
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return out, fmt.Errorf("read %s: %w", name, err)
	}

	out.was = raw

	return out, nil
}

func moduleVersionFile() (versionFile, error) {
	out, err := readVersionFile(moduleFile)
	if err != nil {
		return out, err
	}

	found, err := starlark.ModuleArg(string(out.was), cmdVersion)
	if err != nil {
		return out, errUnsureModule
	}

	if found.Text != "" {
		out.held, out.version = initman.ModuleVersion("."), [2]int{found.Start, found.End}
	}

	return out, nil
}

func manifestVersionFile() (versionFile, error) {
	out, err := readVersionFile(pack.ManifestFile)
	if err != nil || out.was == nil {
		return out, err
	}

	text, err := swap.Text(out.was)
	if err != nil {
		return out, fmt.Errorf("%s: %w", pack.ManifestFile, err)
	}

	values, err := topStrings(text)
	if err != nil {
		return out, err
	}

	skipped := len(out.was) - len(text)
	span := func(value jsonString) [2]int { return [2]int{skipped + value.start, skipped + value.end} }

	version, found := values[cmdVersion]
	if !found {
		return out, nil
	}

	out.held, out.pkg, out.version = version.text, values["name"].text, span(version)

	key, found := values["cache_key"]

	man, code := pack.Parse(text)
	if found && code == "" {
		out.key, out.manifest = span(key), &man
	}

	return out, nil
}

func (f *versionFile) bumped(next string) []byte {
	first, second := splice{text: next, at: f.version}, splice{text: "", at: f.key}

	if f.manifest != nil {
		man := *f.manifest
		man.Version = next

		key, code := manifest.CacheKey(man)
		if code == "" {
			second.text = key
		}
	}

	if second.at[0] > first.at[0] {
		first, second = second, first
	}

	out := slices.Clone(f.was)

	for _, edit := range []splice{first, second} {
		if edit.text != "" {
			out = slices.Replace(out, edit.at[0], edit.at[1], []byte(edit.text)...)
		}
	}

	return out
}

func writeVersions(files []versionFile, next string) error {
	for idx := range files {
		file := &files[idx]

		err := swap.File(file.name, file.bumped(next), bumpMode)
		if err == nil {
			continue
		}

		for _, done := range files[:idx] {
			err = errors.Join(err, swap.File(done.name, done.was, bumpMode))
		}

		return fmt.Errorf("write %s, so the version stays as it was: %w", file.name, err)
	}

	return nil
}

func nextVersion(old, asked string) (string, error) {
	next := strings.TrimPrefix(asked, "v")

	switch asked {
	case bumpPatch, bumpMinor, bumpMajor:
		counted, err := countedFrom(old, asked)
		if err != nil {
			return "", err
		}

		next = counted
	default:
	}

	if manifest.ValidVersion(next) {
		return next, nil
	}

	entry := bumpDoc()

	return "", usageError(fmt.Sprintf(
		"%q is not patch, minor, major or a version such as 1.2.0 that rtly can publish. Usage: %s",
		next, entry.usageLine(),
	))
}

func countedFrom(old, level string) (string, error) {
	var nums [3]int

	pre := semver.Prerelease("v" + old)
	core := strings.TrimSuffix(semver.Canonical("v"+old), pre)

	_, err := fmt.Sscanf(core, "v%d.%d.%d", &nums[0], &nums[1], &nums[2])
	if err != nil || !semver.IsValid("v"+old) {
		return "", usageError(
			old + " is not a version to count from: name the new one, such as 1.2.0",
		)
	}

	at := slices.Index([]string{bumpMajor, bumpMinor, bumpPatch}, level)
	below := nums[at+1:]

	if pre == "" || slices.ContainsFunc(below, func(num int) bool { return num != 0 }) {
		nums[at]++

		clear(below)
	}

	return fmt.Sprintf("%d.%d.%d", nums[0], nums[1], nums[2]), nil
}

type jsonString struct {
	text       string
	start, end int
}

func topStrings(text []byte) (map[string]jsonString, error) {
	dec := json.NewDecoder(bytes.NewReader(text))

	first, err := dec.Token()
	if err != nil || first != json.Delim('{') {
		return nil, errNotOneJSON
	}

	out := map[string]jsonString{}

	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, errNotOneJSON
		}

		var value json.RawMessage

		err = dec.Decode(&value)
		if err != nil {
			return nil, errNotOneJSON
		}

		name, isText := key.(string)
		if !isText {
			return nil, errNotOneJSON
		}

		err = noteString(out, name, value, int(dec.InputOffset()))
		if err != nil {
			return nil, err
		}
	}

	_, unclosed := dec.Token()
	if unclosed != nil {
		return nil, errNotOneJSON
	}

	_, after := dec.Token()
	if !errors.Is(after, io.EOF) {
		return nil, errNotOneJSON
	}

	return out, nil
}

func noteString(out map[string]jsonString, name string, value json.RawMessage, end int) error {
	var str string

	if value[0] != '"' || json.Unmarshal(value, &str) != nil {
		if name == cmdVersion {
			return errNotText
		}

		return nil
	}

	_, twice := out[name]
	if twice && (name == cmdVersion || name == "cache_key") {
		return errTwice
	}

	out[name] = jsonString{text: str, start: end - len(value) + 1, end: end - 1}

	return nil
}

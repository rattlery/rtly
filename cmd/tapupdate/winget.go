package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
	"github.com/rattlery/rtly/internal/fetch"
)

const (
	community = "microsoft/winget-pkgs"
	publisher = "Aureliolo"
	packageID = "Rattlery.rtly"
	manifests = "manifests/r/Rattlery/rtly"
	raw       = "Accept: application/vnd.github.raw"
	arm64     = "rtly_windows_arm64.zip"
	private   = 0o600
	folders   = 0o750
	settle    = 5 * time.Second
	forkTries = 24
)

var (
	errUnreleased = errors.New("not a published release")
	errNotNewer   = errors.New("winget already has this version or a newer one")
	errOpen       = errors.New("a pull request for this version is already open")
	errZip        = errors.New("the released zip does not match the signed checksums")
	errManifest   = errors.New("the newest winget manifest is not as expected")
	errTemplate   = errors.New("the pull request template of winget-pkgs has changed")
	errNoRun      = errors.New("only the winget workflow submits, after its test has passed")
	errUnverified = errors.New(
		"GitHub does not show the commit as verified, so no pull request was opened",
	)
)

type wingetTools struct {
	run      runner
	validate func(ctx context.Context, folder string) (bool, error)
	wait     func(time.Duration)
	out      io.Writer
	passed   string
	armless  bool
}

type installer struct {
	architecture, zip, hash string
}

type offer struct {
	tag, version, previous, date, notes, tested, account string
	installers                                           []installer
	others                                               []string
	armless                                              bool
}

type answers struct {
	schema    string
	validated bool
}

type proposal struct {
	title, body string
	files       []file
}

type mode struct {
	folder string
	submit bool
}

func wingetMode(args []string) (mode, error) {
	chosen := mode{folder: "", submit: false}
	if len(args) == 0 || !release.ValidEntry("rtly", args[0]) {
		return chosen, errUsage
	}

	flags := flag.NewFlagSet("winget", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&chosen.submit, "submit", false, "")
	flags.StringVar(&chosen.folder, "dry-run", "", "")

	err := flags.Parse(args[1:])
	if err != nil || flags.NArg() != 0 || chosen.submit == (chosen.folder != "") {
		return chosen, errUsage
	}

	return chosen, nil
}

func winget(ctx context.Context, args []string, tools *wingetTools, keys []hybrid.PublicKey) error {
	chosen, err := wingetMode(args)
	if err != nil {
		return err
	}

	if chosen.submit && tools.passed == "" {
		return errNoRun
	}

	// A dry run lets our own open pull request pass, so the submit step can end green on it.
	spared := branchOf(strings.TrimPrefix(args[0], "v"))

	if chosen.submit {
		held, ownErr := ours(ctx, strings.TrimPrefix(args[0], "v"), tools)
		if held || ownErr != nil {
			return ownErr
		}

		spared = ""
	}

	next, err := newOffer(ctx, args[0], spared, tools.run, keys)
	if err != nil {
		return err
	}

	if chosen.submit {
		return submit(ctx, next, tools)
	}

	found, err := propose(ctx, next, chosen.folder, tools)
	if err != nil {
		return err
	}

	return keep(found, chosen.folder, tools.out)
}

func newOffer(
	ctx context.Context,
	tag, spared string,
	run runner,
	keys []hybrid.PublicKey,
) (*offer, error) {
	next := &offer{
		tag:        tag,
		version:    strings.TrimPrefix(tag, "v"),
		previous:   "",
		date:       "",
		notes:      "",
		tested:     "",
		account:    publisher,
		installers: nil,
		others:     nil,
		armless:    false,
	}

	var err error

	err = released(ctx, next, run)
	if err != nil {
		return nil, err
	}

	next.previous, err = newestOffered(ctx, run)
	if err != nil {
		return nil, err
	}

	if !fetch.IsNewer(next.version, next.previous) {
		return nil, fmt.Errorf("%w: it has %s", errNotNewer, next.previous)
	}

	next.others, err = noneOpen(ctx, next.version, spared, run)
	if err != nil {
		return nil, err
	}

	next.installers, err = installers(ctx, tag, run, keys)

	return next, err
}

func released(ctx context.Context, next *offer, run runner) error {
	text, err := run(
		ctx,
		"release",
		"view",
		next.tag,
		"--repo",
		source,
		"--json",
		"isDraft,isPrerelease,publishedAt,body",
	)
	if err != nil {
		return fmt.Errorf("%w: %s: %w", errUnreleased, next.tag, err)
	}

	var held struct {
		PublishedAt  time.Time `json:"publishedAt"`
		Body         string    `json:"body"`
		IsDraft      bool      `json:"isDraft"`
		IsPrerelease bool      `json:"isPrerelease"`
	}

	err = json.Unmarshal(text, &held)
	if err != nil || held.IsDraft || held.IsPrerelease || held.PublishedAt.IsZero() {
		return fmt.Errorf("%w: %s", errUnreleased, next.tag)
	}

	next.date, next.notes = held.PublishedAt.UTC().Format(time.DateOnly), held.Body

	return nil
}

func names(ctx context.Context, folder string, run runner) ([]string, error) {
	text, err := run(ctx, "api", "repos/"+community+"/contents/"+folder, "--jq", ".[].name")

	return strings.Fields(string(text)), err
}

func newestOffered(ctx context.Context, run runner) (string, error) {
	versions, err := names(ctx, manifests, run)
	if err != nil {
		return "", err
	}

	newest := ""

	for _, version := range versions {
		if newest == "" || fetch.IsNewer(version, newest) {
			newest = version
		}
	}

	if newest == "" {
		return "", fmt.Errorf("%w: there is none", errManifest)
	}

	return newest, nil
}

// Other people's pull requests are named by number only, never by their titles.
func noneOpen(ctx context.Context, version, spared string, run runner) ([]string, error) {
	text, err := run(
		ctx,
		"pr",
		"list",
		"--repo",
		community,
		"--state",
		"open",
		"--search",
		packageID+" in:title",
		"--json",
		"number,headRefName,title",
		"--jq",
		`.[] | "\(.number) \(.headRefName) \(.title)"`,
	)
	if err != nil {
		return nil, err
	}

	others := []string{}

	for line := range strings.SplitSeq(strings.TrimSpace(string(text)), "\n") {
		held := strings.Fields(line)
		if len(held) < 3 || !slices.Contains(held[2:], packageID) {
			continue
		}

		switch {
		case !slices.Contains(held[2:], version):
			others = append(others, "#"+held[0])
		case held[1] != spared:
			return nil, fmt.Errorf("%w: #%s in %s", errOpen, held[0], community)
		default:
		}
	}

	return others, nil
}

func installers(
	ctx context.Context,
	tag string,
	run runner,
	keys []hybrid.PublicKey,
) ([]installer, error) {
	sums, err := signedSums(ctx, tag, run, keys)
	if err != nil {
		return nil, err
	}

	found := []installer{{architecture: "x64", zip: windows, hash: ""}}
	if _, listed := sums[arm64]; listed {
		found = append(found, installer{architecture: "arm64", zip: arm64, hash: ""})
	}

	for index, held := range found {
		zip, readErr := asset(ctx, tag, held.zip, run)
		if readErr != nil {
			return nil, readErr
		}

		sum := sha256.Sum256(zip)
		if hex.EncodeToString(sum[:]) != sums[held.zip] {
			return nil, fmt.Errorf("%w: %s", errZip, held.zip)
		}

		found[index].hash = strings.ToUpper(sums[held.zip])
	}

	return found, nil
}

func propose(
	ctx context.Context,
	next *offer,
	folder string,
	tools *wingetTools,
) (*proposal, error) {
	found := &proposal{title: "Update: " + packageID + " to " + next.version, body: "", files: nil}

	var err error

	var changed []string

	found.files, changed, err = updated(ctx, next, tools.run)
	if err != nil {
		return nil, err
	}

	target, err := lay(found.files, folder)
	if err != nil {
		return nil, err
	}

	checked := answers{schema: schemaOf(found.files), validated: false}

	checked.validated, err = tools.validate(ctx, target)
	if err != nil {
		return nil, err
	}

	checked.validated = checked.validated || next.tested != ""

	found.body, err = pullBody(ctx, next, checked, changed, tools.run)

	return found, err
}

func updated(ctx context.Context, next *offer, run runner) ([]file, []string, error) {
	listed, err := names(ctx, manifests+"/"+next.previous, run)
	if err != nil {
		return nil, nil, err
	}

	files, changed, dated, hashed := []file{}, []string{}, false, false

	for _, name := range listed {
		old, readErr := run(ctx, "api",
			"repos/"+community+"/contents/"+manifests+"/"+next.previous+"/"+name, "-H", raw)
		if readErr != nil {
			return nil, nil, readErr
		}

		text, held := rewrite(string(old), name, next)
		dated = dated || strings.Contains(text, "\nReleaseDate: "+next.date)
		hashed = hashed || held

		for _, key := range differing(string(old), text, next) {
			if !slices.Contains(changed, key) {
				changed = append(changed, key)
			}
		}

		files = append(files, file{manifests + "/" + next.version + "/" + name, []byte(text)})
	}

	if !dated || !hashed {
		return nil, nil, fmt.Errorf("%w: no release date or installers to replace", errManifest)
	}

	return files, changed, nil
}

// winget validate takes a folder that holds nothing but the manifests.
func lay(files []file, folder string) (string, error) {
	target := ""

	for _, next := range files {
		path := filepath.Join(folder, filepath.FromSlash(next.path))
		target = filepath.Dir(path)

		err := os.MkdirAll(target, folders)
		if err == nil {
			err = os.WriteFile(path, next.body, private)
		}

		if err != nil {
			return "", fmt.Errorf("write %s: %w", path, err)
		}
	}

	return target, nil
}

func schemaOf(files []file) string {
	for _, held := range files {
		if _, after, ok := strings.Cut(string(held.body), "\nManifestVersion: "); ok {
			return strings.TrimSpace(after)
		}
	}

	return ""
}

func rewrite(old, name string, next *offer) (string, bool) {
	text, hashed := bumped(old, next), false

	switch {
	case strings.HasSuffix(name, ".installer.yaml"):
		text, hashed = replaced(text, "Installers", installerBlock(next), false)
	case strings.HasSuffix(name, ".locale.en-US.yaml"):
		text = listed(text, next.notes)
	default:
	}

	return text, hashed
}

func bumped(old string, next *offer) string {
	text := strings.ReplaceAll(
		old,
		"PackageVersion: "+next.previous,
		"PackageVersion: "+next.version,
	)
	text = strings.ReplaceAll(text, "/v"+next.previous, "/v"+next.version)

	return regexp.MustCompile(`(?m)^ReleaseDate: \S+`).
		ReplaceAllString(text, "ReleaseDate: "+next.date)
}

func installerBlock(next *offer) string {
	lines := make([]string, 0, 1+3*len(next.installers))

	lines = append(lines, "Installers:")
	for _, held := range next.installers {
		lines = append(lines, "- Architecture: "+held.architecture,
			"  InstallerUrl: "+download(next.tag, held.zip),
			"  InstallerSha256: "+held.hash)
	}

	return strings.Join(lines, "\n") + "\n"
}

// Only the boxes this run can answer are ticked.
func pullBody(
	ctx context.Context,
	next *offer,
	checked answers,
	changed []string,
	run runner,
) (string, error) {
	template, err := run(
		ctx,
		"api",
		"repos/"+community+"/contents/.github/PULL_REQUEST_TEMPLATE.md",
		"-H",
		raw,
	)
	if err != nil {
		return "", err
	}

	ticks := []string{"Contributor License Agreement", "other open", "only modifies one"}
	note := "`winget validate` was not run, and I did not try this manifest with `winget install`."

	if checked.validated {
		major := checked.schema[:max(0, strings.LastIndex(checked.schema, "."))]
		ticks = append(ticks, "Validated manifest locally", "["+major+" schema]")
		note = "I did not try this manifest with `winget install` before opening this pull request."
	}

	if next.tested != "" {
		ticks = append(ticks, "Tested manifest locally")
		note = "I tested install, upgrade and uninstall with these manifests on " + runners(next) +
			", with the Windows prompt for downloaded programs turned off because " +
			"nobody can answer it there: " + next.tested
	}

	opening := "I am the publisher of rtly. This updates "
	if next.account != publisher {
		opening = "This is an automated update from the publisher of rtly. It updates "
	}

	also := ""
	if len(changed) > 0 {
		also = " Also changed: " + strings.Join(changed, ", ") + "."
	}

	description := opening + packageID + " from " + next.previous + " to " + next.version +
		". The version, the links that name it, the installer hash and the release date change." +
		also + "\n\nRelease notes: https://github.com/" + source + "/releases/tag/" +
		next.tag + "\n\n" + note

	body, err := fill(string(template), ticks, description)
	if next.tested != "" {
		body = regexp.MustCompile(`(?m)^- \[x\] (Tested|Validated) manifest locally.*`).
			ReplaceAllString(body, "${0} (in the run above)")
	}

	return body, err
}

func runners(next *offer) string {
	switch {
	case len(next.installers) == 1:
		return "a GitHub hosted Windows runner"
	case next.armless:
		return "a GitHub hosted Windows runner (x64; arm64 could not be installed there)"
	default:
		return "GitHub hosted Windows runners (x64 and arm64)"
	}
}

func fill(template string, ticks []string, description string) (string, error) {
	lines, described := []string{}, false

	for line := range strings.SplitSeq(strings.ReplaceAll(template, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "<!--") || strings.HasPrefix(trimmed, "- Resolves #[") {
			continue
		}

		if box, open := strings.CutPrefix(line, "- [ ] "); open &&
			slices.ContainsFunc(
				ticks,
				func(tick string) bool { return strings.Contains(box, tick) },
			) {
			line = "- [x] " + box
		}

		lines = append(lines, line)

		if strings.HasPrefix(line, "## ") && strings.HasSuffix(trimmed, "Description") {
			lines, described = append(lines, "", description), true
		}
	}

	if !described {
		return "", errTemplate
	}

	return strings.TrimSpace(strings.Join(lines, "\n")) + "\n", nil
}

func validate(ctx context.Context, folder string) (bool, error) {
	program, err := exec.LookPath("winget")
	if err != nil {
		return false, nil //nolint:nilerr // the pull request then says it was not run
	}

	//nolint:gosec // fixed program
	cmd := exec.CommandContext(ctx, program, "validate", "--manifest", folder)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr

	err = cmd.Run()
	if err != nil {
		return false, fmt.Errorf("winget validate: %w", err)
	}

	return true, nil
}

func keep(found *proposal, folder string, out io.Writer) error {
	for name, text := range map[string]string{"title.txt": found.title + "\n", "body.md": found.body} {
		path := filepath.Join(folder, name)

		err := os.WriteFile(path, []byte(text), private)
		if err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
	}

	names := []string{"title.txt", "body.md"}
	for _, held := range found.files {
		names = append(names, held.path)
	}

	_, err := fmt.Fprintf(
		out,
		"Dry run: nothing was pushed. Written to %s:\n%s\n",
		folder,
		strings.Join(names, "\n"),
	)
	if err != nil {
		return fmt.Errorf("print the file names: %w", err)
	}

	return nil
}

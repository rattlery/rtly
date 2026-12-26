package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/swap"
)

var packagesDir = filepath.Join(".rtly", "pkgs") //nolint:gochecknoglobals // a joined path

const projectNote = " The project folder is the nearest one, from here upwards, with rtly.toml or rtly.lock."

// keepBazelOut lists the folders that hold dependencies in .bazelignore.
func keepBazelOut(deps env, args []string) {
	if !mayInstall(args) || !bazel.IsProject(".") {
		return
	}

	lines, err := bazel.Ignore(".", filepath.Dir(packagesDir), fetch.VendorPath)

	said := "Added to .bazelignore"
	if err != nil {
		said = "Warning: " + err.Error() + ", so add this line to .bazelignore"
	}

	for _, line := range lines {
		say.Printf(deps.stdout, "%s: %s\n", said, line)
	}

	rc := bazel.AddImport
	if slices.ContainsFunc(args, isLockedFlag) {
		rc = bazel.KeepRC
	}

	shareBazelCache(deps, ".", rc)
}

func shareBazelCache(deps env, dir string, rc bazel.RCEdit) {
	writeCacheLines(deps, dir, rc, cacheWords{fresh: false, builds: true})
}

// shareNewCache does the same in a folder rtly just made, where its own lines are no news.
func shareNewCache(ctx context.Context, deps env, dir string) {
	writeCacheLines(deps, dir, bazel.AddImport,
		cacheWords{fresh: true, builds: checkHost(ctx, cmdBuild) == nil})
}

// cacheWords is which of the lines about the shared cache are news to the reader.
type cacheWords struct{ fresh, builds bool }

func sayCacheLines(deps env, lines []string, words cacheWords, err error) {
	said := "Added to .bazelrc"
	if err != nil {
		said = "Warning: " + err.Error() + ", so add this line to .bazelrc"
	}

	if !words.fresh || err != nil {
		for _, line := range lines {
			say.Printf(deps.stdout, "%s: %s\n", said, line)
		}
	}

	if err != nil && len(lines) == 0 {
		say.Printf(deps.stdout, "Warning: %s, so Bazel keeps no shared cache here.\n", err.Error())
	}
}

func writeCacheLines(deps env, dir string, rc bazel.RCEdit, words cacheWords) {
	lines, state, err := bazel.ShareCache(dir, rc)

	sayCacheLines(deps, lines, words, err)

	if state == bazel.CacheOff {
		return
	}

	fetch.IgnoreInstalled(dir)

	if state == bazel.CacheNew && err == nil && words.builds {
		say.Printf(
			deps.stdout,
			"Bazel now keeps what it builds and proves in %s, shared by your projects "+
				"and by rtly run, build and install, up to about %d GB. rtly cache clean empties it.\n",
			bazel.CacheShown,
			bazel.CacheLimitGB,
		)
	}

	bazel.TrimCache(bazel.CacheDir(), bazel.CacheLimit, time.Now())
}

// mayInstall reports whether the command may have written a folder of dependencies.
func mayInstall(args []string) bool {
	switch args[0] {
	case cmdAdd, cmdRemove, cmdUpdate, cmdLock, cmdFetch, cmdVendor:
		return !slices.Contains(args, flagDryRun) && !slices.Contains(args, flagCheck)
	case cmdAudit, cmdTidy:
		return slices.Contains(args, flagFix) && !slices.Contains(args, flagDryRun)
	default:
		return false
	}
}

// enterProject moves to the project folder above, as cargo does, and returns the way back.
func enterProject(name string, stderr io.Writer) func() {
	stay := func() {}

	here, err := os.Getwd()
	if err != nil || !projectCommand(name) {
		return stay
	}

	dir := projectAbove(here)
	if dir == here || os.Chdir(dir) != nil {
		return stay
	}

	say.Printf(stderr, "Using the project in %s\n", dir)

	return func() { _ = os.Chdir(here) } //nolint:errcheck // the folder it just came from
}

// projectCommand reports whether the command works on the project it is run in.
func projectCommand(name string) bool {
	return slices.Contains([]string{
		cmdAdd, cmdRemove, cmdTidy, cmdUpdate, cmdOutdated, cmdTree, cmdWhy, cmdList,
		cmdLicenses, cmdSBOM, cmdLock, cmdFetch, cmdVendor, cmdVerify, cmdAudit,
	}, name)
}

func projectAbove(here string) string {
	for dir := here; ; dir = filepath.Dir(dir) {
		for _, name := range []string{config.FileName, lock.FileName} {
			_, err := os.Stat(filepath.Join(dir, name))
			if err == nil {
				return dir
			}
		}

		if bazel.IsProject(dir) || dir == filepath.Dir(dir) {
			return here
		}
	}
}

func addAll(ctx context.Context, deps env, specs []string) error {
	if len(specs) == 1 {
		return addWith(ctx, deps, specs[0], addDirect)
	}

	saved, err := saveProject()
	if err != nil {
		return err
	}

	defer func() { _ = os.RemoveAll(saved.dir) }() //nolint:errcheck // a temporary copy

	var held bytes.Buffer

	out, reply := deps.stdout, map[string]any{}
	quiet := deps
	quiet.stdout = io.Writer(&held)

	if outer, ok := out.(replyWriter); ok {
		quiet.stdout = replyInto(&held, reply)
		defer func() { maps.Copy(outer.reply, reply) }()
	}

	for _, text := range specs {
		err = addWith(ctx, quiet, text, addTogether)
		if err != nil {
			clear(reply)

			if rated, kept := ctx.Value(ratedKey{}).(*bool); kept {
				*rated = false
			}

			say.Printf(out, "Nothing was added.\n")

			return errors.Join(err, saved.restore())
		}
	}

	say.Printf(out, "%s", held.String())

	if !bazel.IsProject(".") && !isDry(ctx) {
		say.Printf(
			out,
			"Next: the files are in %s, but %s\n",
			filepath.ToSlash(packagesDir),
			noBazel,
		)
	}

	return nil
}

// orAsBefore puts the project back when change fails. A project it cannot copy is changed all the same.
func orAsBefore(change func() error) error {
	saved, saveErr := saveProject()

	defer func() { _ = os.RemoveAll(saved.dir) }() //nolint:errcheck // a temporary copy

	err := change()
	if err == nil || saveErr != nil {
		return err
	}

	return errors.Join(err, saved.restore())
}

type projectCopy struct {
	files    map[string][]byte
	dir      string
	packages bool
}

// inCopy runs change in a temporary copy of the project, so a stopped one leaves nothing behind in it.
func inCopy(change func() error) error {
	here, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("copy the project: %w", err)
	}

	files, err := readProject()
	if err != nil {
		return err
	}

	dir, err := os.MkdirTemp("", "rtly-dry-run-*")
	if err != nil {
		return fmt.Errorf("copy the project: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }() //nolint:errcheck // a temporary copy

	for name, data := range files {
		if data == nil {
			continue
		}

		err = os.WriteFile(filepath.Join(dir, name), data, lockPerm)
		if err != nil {
			return fmt.Errorf("copy the project: %w", err)
		}
	}

	_, err = os.Stat(packagesDir)
	if err == nil {
		err = os.CopyFS(filepath.Join(dir, packagesDir), os.DirFS(packagesDir))
		if err != nil {
			return fmt.Errorf("copy the project: %w", err)
		}
	}

	err = os.Chdir(dir)
	if err != nil {
		return fmt.Errorf("copy the project: %w", err)
	}

	defer func() { _ = os.Chdir(here) }() //nolint:errcheck // the folder it just came from

	return change()
}

type dryKey struct{}

func withDry(ctx context.Context) context.Context {
	return context.WithValue(ctx, dryKey{}, true)
}

func isDry(ctx context.Context) bool {
	return ctx.Value(dryKey{}) != nil
}

// would words a change that a dry run only previews.
func would(ctx context.Context, done string) string {
	if !isDry(ctx) {
		return done
	}

	switch done {
	case "Added":
		return "Would add"
	case "Locked":
		return "Would lock"
	case "Removed":
		return "Would remove"
	case "Marked":
		return "Would mark"
	case "Wrote":
		return "Would write"
	default:
		return done
	}
}

func wouldChange(ctx context.Context, line string) string {
	if !isDry(ctx) {
		return line
	}

	return strings.NewReplacer(
		" now asks for ", " would ask for ",
		" now has ", " would have ",
		" no longer has ", " would no longer have ",
		" no longer lists ", " would no longer list ",
	).Replace(line)
}

func previewAdd(ctx context.Context, deps env, specs []string) error {
	err := inCopy(func() error {
		before, err := readProject()
		if err != nil {
			return err
		}

		err = addAll(withDry(ctx), deps, specs)
		if err != nil {
			return err
		}

		for name, data := range before {
			if !hasOldNames(name, data) {
				delete(before, name)
			}
		}

		sayRewritten(deps.stdout, "Would rewrite", before)

		return nil
	})
	if err != nil {
		return err
	}

	wireAdded(withDry(ctx), deps)
	deps.put("dry_run", true)
	sayRated(ctx, deps)
	say.Printf(deps.stdout, "Dry run: nothing was changed.\n")

	return nil
}

func readProject() (map[string][]byte, error) {
	files := map[string][]byte{}

	for _, name := range []string{
		config.FileName, lock.FileName, pack.ManifestFile, moduleFile, bazelRC,
	} {
		data, err := swap.Read(name)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}

		files[name] = data
	}

	return files, nil
}

func saveProject() (projectCopy, error) {
	saved := projectCopy{files: nil, dir: "", packages: false}

	files, err := readProject()
	if err != nil {
		return saved, err
	}

	saved.files = files

	dir, err := os.MkdirTemp("", "rtly-add-*")
	if err != nil {
		return saved, fmt.Errorf("copy the project: %w", err)
	}

	saved.dir = dir

	_, err = os.Stat(packagesDir)
	if err != nil {
		return saved, nil //nolint:nilerr // no packages yet
	}

	saved.packages = true

	err = os.CopyFS(dir, os.DirFS(packagesDir))
	if err != nil {
		return saved, fmt.Errorf("copy the project: %w", err)
	}

	return saved, nil
}

func (p projectCopy) restore() error {
	var failed []error

	for name, data := range p.files {
		err := putBack(name, data)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			failed = append(failed, err)
		}
	}

	return errors.Join(append(failed, p.restorePackages())...)
}

func putBack(name string, data []byte) error {
	if data == nil {
		return os.Remove(name) //nolint:wrapcheck // names the file itself
	}

	now, err := os.ReadFile(name) //nolint:gosec // the project folder
	if err == nil && bytes.Equal(now, data) {
		return nil
	}

	switch name {
	case lock.FileName:
		return lock.Replace(".", data) //nolint:wrapcheck // worded by lock
	case bazelRC:
		return bazel.WriteRC(".", data) //nolint:wrapcheck // worded by bazel
	}

	return swap.File(name, data, newFilePerm) //nolint:wrapcheck // worded by swap
}

// restorePackages puts back the package folders only, so nothing else below pkgs is touched.
func (p projectCopy) restorePackages() error {
	var failed []error

	now, then := os.DirFS(packagesDir), os.DirFS(p.dir)

	for _, pkg := range slices.Concat(packageFolders(now), packageFolders(then)) {
		owner, name := lock.SplitName(pkg)

		err := pkgdir.Remove(".", owner, name)
		if err != nil {
			failed = append(failed, err)

			continue
		}

		_, missing := fs.Stat(then, pkg)
		if missing == nil {
			from := os.DirFS(filepath.Join(p.dir, owner, name))
			failed = append(failed, os.CopyFS(filepath.Join(packagesDir, owner, name), from))
		}

		for dir := owner; dir != "."; dir = path.Dir(dir) {
			folder := filepath.Join(packagesDir, dir)
			_ = os.Remove(folder) //nolint:errcheck // only when it is empty
		}
	}

	if !p.packages && !pkgdir.Linked(packagesDir) {
		_ = os.Remove(packagesDir) //nolint:errcheck // only when it is empty
	}

	return errors.Join(failed...)
}

func packageFolders(pkgs fs.FS) []string {
	var found []string

	visit := func(dir string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() || !lock.VersionRE.MatchString(path.Base(dir)) {
			return nil //nolint:nilerr // an unreadable folder holds no package
		}

		if pkg := path.Dir(dir); !slices.Contains(found, pkg) {
			_, _, bad := manifest.ParseName(pkg)
			if bad == nil {
				found = append(found, pkg)
			}
		}

		return fs.SkipDir
	}

	_ = fs.WalkDir(pkgs, ".", visit) //nolint:errcheck // visit never fails

	return found
}

func addedLine(ctx context.Context, client *fetch.Client, res *fetch.Result) (string, standing) {
	got := hubStanding(ctx, client, res)

	enforce(fetch.Extra(ctx), client, res.Name, res.Version, &got)

	return strings.Join([]string{
		res.Name + "@" + res.Version,
		"Proof: " + got.Proof,
		"Trust: " + shownTrust(res.TrustTier, got),
		"Re-check: " + recheckText(got, got.Recheck),
	}, ". "), got
}

// hubStanding is what the hub's package page says of the version, or else what the index does.
func hubStanding(ctx context.Context, client *fetch.Client, res *fetch.Result) standing {
	via := ""
	if res.Imported {
		via = viaImport
	}

	got := standingOf(res.Tier, via, nil)

	doc, err := readPackage(fetch.Extra(ctx), client, res.Name)
	ver := doc.version(res.Version)

	// A saved page can lack the version, and then knows less than the saved index row.
	if errors.Is(err, fetch.ErrNetwork) || err == nil && client.Offline && ver.Tier == "" {
		got.Recheck = wordNotAsked

		return got
	}

	if err != nil {
		return got
	}

	if !res.Imported {
		via = ver.Via
	}

	return withReason(standingOf(ver.Tier, via, ver.Recheck), ver.Recheck)
}

func withReason(got standing, check *hubRecheck) standing {
	got.Recheck += provedCount(got, check)

	if check != nil && check.Status == recheckSkip && check.Reason != "" {
		got.Recheck += " (" + check.Reason + ")"
	}

	return got
}

func unproved(got standing) bool {
	return slices.Contains([]string{wordNotSeen, wordFailed, wordNoProofs}, got.Proof)
}

func warnUnlocked(out io.Writer, file lock.File) {
	cfg, err := config.Load(".")
	if err != nil {
		return
	}

	for _, name := range cfg.Dependencies {
		if _, found := file.Find(name); !found {
			say.Printf(
				out,
				"Warning: %s is in rtly.toml and not in rtly.lock, so it was not verified: run rtly lock.\n",
				name,
			)
		}
	}
}

// warnStale says what rtly.toml asks for that rtly.lock does not hold, and whether it said anything.
func warnStale(deps env) (bool, error) {
	problems, err := drift()
	if err != nil || len(problems) == 0 {
		return false, err
	}

	say.Printf(
		deps.stdout,
		"Warning: rtly.lock is out of date, run rtly lock:\n  %s\n",
		strings.Join(problems, "\n  "),
	)

	return true, nil
}

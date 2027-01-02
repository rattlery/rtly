package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/selfupdate"
	"github.com/rattlery/rtly/internal/toolchain"
	"golang.org/x/mod/semver"
)

const (
	releaseWait  = 30 * time.Second
	flagCI       = "--ci"
	flagUpdateCI = "--update-ci"
	flagTest     = "--test"

	flagDescription = "--description"
	flagKeywords    = "--keywords"
	flagLicense     = "--license"
	flagToolchain   = "--toolchain"
)

const initUsage = "Usage: rtly init [--ci] [--update-ci] [--test] [--name github.com/owner/name] " +
	"[--version V] [--description T] " +
	"[--keywords a,b] [--license L] [--toolchain H] [--yes] [dir], or rtly init --agents [dir]"

func parseInit(args []string) (*initman.Options, string, error) {
	opts := new(initman.Options)

	dir, seenDir := ".", false

	targets := map[string]*string{
		flagName: &opts.Name, flagVersion: &opts.Version, flagDescription: &opts.Description,
		flagLicense: &opts.License, flagToolchain: &opts.Toolchain,
	}

	for idx := 0; idx < len(args); idx++ {
		if ciFlag(opts, args[idx]) {
			continue
		}

		if args[idx] == flagKeywords && idx+1 < len(args) {
			idx++
			opts.Keywords = initman.ParseKeywords(args[idx])

			continue
		}

		if target, ok := targets[args[idx]]; ok {
			if idx+1 >= len(args) {
				return opts, dir, usageError(initUsage)
			}

			idx++
			*target = args[idx]

			if args[idx] == "" {
				opts.Notes = append(opts.Notes, args[idx-1]+" is empty, so it was ignored")
			}

			continue
		}

		if strings.HasPrefix(args[idx], "-") {
			return opts, dir, usageError(initUsage)
		}

		if seenDir {
			return opts, dir, twoFolders(dir, args[idx])
		}

		dir, seenDir = args[idx], true
	}

	return opts, dir, nil
}

func ciFlag(opts *initman.Options, arg string) bool {
	switch arg {
	case flagCI:
		opts.CI = true
	case flagTest:
		opts.CI, opts.Test = true, true
	default:
		return false
	}

	return true
}

// askMissing asks for what only the author knows, and tells whether anything was answered.
func askMissing(stdin io.Reader, out io.Writer, opts *initman.Options) bool {
	reader, answered := bufio.NewReader(stdin), false

	for _, field := range []struct {
		value *string
		ask   string
	}{
		{&opts.Name, "Name (github.com/owner/name)"},
		{&opts.Description, "Description"},
		{&opts.License, "Licence (SPDX, such as MIT or Apache-2.0)"},
	} {
		if *field.value != "" {
			continue
		}

		say.Printf(out, "%s: ", field.ask)

		line, err := reader.ReadString('\n')
		*field.value = strings.TrimSpace(line)
		answered = answered || *field.value != ""

		if err != nil {
			break
		}
	}

	return answered
}

func inferAsking(
	ctx context.Context,
	deps env,
	dir string,
	opts *initman.Options,
) error {
	err := initman.Infer(ctx, dir, opts)
	if errors.Is(err, initman.ErrMissing) && canAsk(deps) &&
		askMissing(deps.stdin, deps.stdout, opts) {
		opts.Name = strings.ToLower(fetch.FromAddress(opts.Name))

		err = typedInFull(ctx, dir, opts.Name)
		if err != nil {
			return err
		}

		err = initman.Infer(ctx, dir, opts)
		opts.Notes = slices.Compact(opts.Notes)
	}

	return err //nolint:wrapcheck // already worded for the user
}

// usePublishedName keeps the name the hub has for this repository's package when it sits in a
// sub-folder, where the folder would name it otherwise.
func usePublishedName(ctx context.Context, deps env, dir string, opts *initman.Options) {
	repo := publishedAbove(ctx, deps, dir, opts)
	if repo == "" {
		return
	}

	byFolder := namedByFolder(repo, dir)
	found := repo + " is on Rattlery already, from this repository"

	top, err := pack.Git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return
	}

	// Nothing but the folder's own library shows that it is that package: a new one in the same
	// repository would publish as its next version, and the log keeps that.
	_, wanted := lock.SplitName(repo)
	if !slices.ContainsFunc(claims.LibraryNames(dir), func(library string) bool {
		return strings.ReplaceAll(strings.ToLower(library), "_", "-") == wanted
	}) {
		opts.Notes = append(opts.Notes, found+": if this folder is its next version, run "+
			"rtly init --name "+repo)

		return
	}

	// A root that is a package of its own may well be the one on the hub.
	for _, own := range []string{pack.ManifestFile, moduleFile} {
		_, err = os.Stat(filepath.Join(strings.TrimSpace(string(top)), own))
		if err == nil {
			opts.Notes = append(opts.Notes, found+": if this folder is its next version, run "+
				"rtly init --name "+repo)

			return
		}
	}

	opts.Name = repo
	opts.Notes = append(opts.Notes, found+", so that is the name: for another package pass "+
		"--name "+byFolder)
}

func namedByFolder(repo, dir string) string {
	owner, _ := lock.SplitName(repo)

	return owner + "/" + initman.FolderSlug(dir)
}

// publishedAbove gives the repository's name where the hub has it and not the folder's.
func publishedAbove(ctx context.Context, deps env, dir string, opts *initman.Options) string {
	man, _ := statedManifest(dir)
	repo := strings.ToLower(initman.Repository(ctx, dir))

	if opts.Name != "" || man.Name != "" || initman.FolderSlug(dir) == "" || repo == "" ||
		deps.client == nil {
		return ""
	}

	byFolder := namedByFolder(repo, dir)

	client, err := newFetch(deps)
	if err != nil || byFolder == repo {
		return ""
	}

	lookup, cancel := context.WithTimeout(ctx, releaseWait)
	defer cancel()

	_, missing := client.Package(lookup, repo)
	_, taken := client.Package(lookup, byFolder)

	// Only a real "no such package" counts: a hub that fails says nothing.
	if missing != nil || !fetch.NoSuchPackage(taken) {
		return ""
	}

	return repo
}

// typedInFull refuses owner/name without a host, and says which full name it takes instead.
func typedInFull(ctx context.Context, dir, name string) error {
	owner, pkg := lock.SplitName(name)
	if pkg == "" || manifest.HasHost(owner) {
		return nil
	}

	return usageError(fetch.UnknownAs(name, initman.HostName(ctx, dir, name)).Error())
}

// dropLocalBlockers drops the missing local toolchain where CI publishes or nothing can run it.
func dropLocalBlockers(deps env, opts *initman.Options, ready *claims.Readiness) {
	if (opts.CI || !deps.canPublish) && opts.Toolchain != "" {
		ready.Blockers = slices.DeleteFunc(ready.Blockers, noToolchain)
	}
}

// init publishes nothing, so a machine that cannot publish is no reason for it to fail.
func dropPlatform(ready *claims.Readiness, failed error) {
	if failed == nil {
		return
	}

	ready.Blockers = slices.DeleteFunc(ready.Blockers, func(blocker error) bool {
		return errors.Is(blocker, errUnsupported)
	})
}

func onlyToolchain(opts *initman.Options) bool {
	return opts.Toolchain == "" && opts.Name != "" && opts.Description != "" && opts.License != ""
}

// workflowAnyway writes the workflow when only the toolchain hash is missing, else returns failed.
func workflowAnyway(
	ctx context.Context, deps env, dir string, given, opts *initman.Options, write ciWriter,
	failed error,
) error {
	if !opts.CI || errors.Is(failed, claims.ErrNoModule) || !onlyToolchain(opts) ||
		writeCI(ctx, deps, dir, opts, write) != nil {
		return failed
	}

	// The manifest is not written, so nothing else would check what was typed.
	// A bad flag value was named before the work.
	bad := initman.Refusal(opts)
	if bad != nil && initman.BadGiven(given) == "" {
		warn(deps, []string{namedFlag(given, bad).Error()})
	}

	warn(deps, []string{
		"rattlery.json was not written: it lacks the compiler hash, and none was found here or read " +
			"from the hub. Run rtly init --ci again to write it before you push a tag, " +
			"or pass --toolchain <hash>",
	})

	return nil
}

// reportReadiness is printReadiness, except that a workflow run only warns about what blocks.
func reportReadiness(deps env, dir string, opts *initman.Options, ready claims.Readiness) {
	if !opts.CI || len(ready.Blockers) == 0 {
		printReadiness(deps, dir, ready)

		return
	}

	warn(deps, ready.Warnings)

	for _, blocker := range ready.Blockers {
		fix := "before rtly publish works, fix: " + strings.TrimSuffix(blocker.Error(), ".")
		warn(deps, []string{fix})
	}
}

// newestToolchain gives the compiler hash of the newest published toolchain, or "" without the hub.
func newestToolchain(ctx context.Context, deps env) func() string {
	return func() string {
		if deps.client == nil {
			return ""
		}

		client, err := newFetch(deps)
		if err != nil {
			return ""
		}

		lookup, cancel := context.WithTimeout(ctx, releaseWait)
		defer cancel()

		doc, err := readPackage(lookup, client, toolchain.Package)
		if err != nil {
			return ""
		}

		hash := doc.version(doc.Latest).Claims.CompilerHash
		if hash != "" {
			say.Printf(
				deps.stdout,
				"No toolchain found here, so rtly took the hash of the newest one on the hub, "+
					"%s %s. Nothing was installed.\n",
				toolchain.Package,
				doc.Latest,
			)
		}

		return hash
	}
}

func noToolchain(err error) bool { return errors.Is(err, claims.ErrNoToolchain) }

func initFailed(deps env, opts *initman.Options, ready claims.Readiness, err error) error {
	// The hub cannot help with a file the project lacks.
	if errors.Is(err, claims.ErrNoModule) {
		warn(deps, ready.Warnings)

		ready.Blockers = slices.DeleteFunc(ready.Blockers, func(blocker error) bool {
			return errors.Is(blocker, errUnsupported) || noToolchain(blocker)
		})
		if len(ready.Blockers) == 0 {
			return blockedError{err}
		}

		return blockedError(ready.Blockers)
	}

	if !deps.canPublish && onlyToolchain(opts) {
		ready.Blockers = slices.DeleteFunc(ready.Blockers, noToolchain)

		return withBlockers(
			deps,
			reworded{
				error: err,
				text:  "rtly needs the hub once to pick a toolchain. Run it again online",
			},
			ready,
		)
	}

	if errors.Is(err, claims.ErrNoToolchain) && slices.ContainsFunc(ready.Blockers, noToolchain) {
		warn(deps, ready.Warnings)

		return blockedError(ready.Blockers)
	}

	return initStopped(deps, opts, ready, err)
}

// initStopped adds what else stands in the way to why the details could not be worked out.
func initStopped(deps env, opts *initman.Options, ready claims.Readiness, err error) error {
	// CI runs on x86-64 Linux, so only the missing flags stop the workflow being written.
	if opts.CI && errors.Is(err, initman.ErrMissing) {
		warn(deps, ready.Warnings)

		return blockedError{err}
	}

	if !deps.canPublish && opts.Toolchain == "" {
		err = fmt.Errorf(
			"%w. The Rattle toolchain runs on x86-64 Linux only: run rtly init there once, "+
				"then commit rattlery.json",
			err,
		)
	}

	return withBlockers(deps, err, ready)
}

// initTarget checks the folder before anything is blamed on a file.
func initTarget(
	ctx context.Context, args []string, update bool,
) (*initman.Options, string, error) {
	opts, dir, err := parseInit(args)
	if err != nil {
		return nil, "", err
	}

	opts.Name = fetch.FromAddress(opts.Name)
	lowerName(opts)

	err = needFolder(dir)
	if err != nil {
		return opts, dir, err
	}

	noteSeveralPackages(dir, opts, update)

	return opts, dir, typedInFull(ctx, dir, opts.Name)
}

func needFolder(dir string) error {
	info, err := os.Stat(dir)
	if err == nil && info.IsDir() {
		return nil
	}

	hint := nameHint(dir)
	if hint == "" {
		hint = ": make it first, or leave the folder out"
	}

	return usageError("there is no folder " + dir + hint)
}

func twoFolders(first, second string) error {
	for _, arg := range []string{first, second} {
		if hint := nameHint(arg); hint != "" {
			return usageError("init takes one folder, and there is no folder " + arg + hint)
		}
	}

	return usageError("init takes one folder, not both " + first + " and " + second +
		": run rtly init once for each folder")
}

func noteSeveralPackages(dir string, opts *initman.Options, update bool) {
	files := os.DirFS(dir)

	_, err := fs.Stat(files, pack.ManifestFile)
	if err == nil {
		return
	}

	found, err := packagesBelow(files)
	if err != nil || len(found) <= 1 {
		return
	}

	command := "rtly init "

	switch {
	case update:
		command += flagUpdateCI + " "
	case opts.CI:
		command += "--ci "
	default:
	}

	opts.Notes = append(opts.Notes, "there are already packages in "+strings.Join(found, ", ")+
		" below "+dir+": to set up one of them, run "+command+
		filepath.ToSlash(filepath.Join(dir, found[0])))
}

func packagesBelow(files fs.FS) ([]string, error) {
	var found []string

	for _, depth := range []string{"*/", "*/*/"} {
		matches, err := fs.Glob(files, depth+pack.ManifestFile)
		if err != nil {
			return nil, fmt.Errorf("look for packages: %w", err)
		}

		for _, match := range matches {
			if !strings.HasPrefix(match, ".") {
				found = append(found, filepath.ToSlash(filepath.Dir(match)))
			}
		}
	}

	return found, nil
}

func nameHint(arg string) string {
	_, statErr := os.Stat(arg)

	_, err := fetch.ParseSpec(arg)
	if err != nil || statErr == nil {
		return ""
	}

	return ": for the package name write --name " + arg + ", for a folder make it first"
}

func emptyFolder(dir string) bool {
	entries, err := os.ReadDir(dir)

	return err == nil && !slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		return entry.Name() != ".git" && entry.Name() != ".rtly"
	})
}

func loweredNote(typed, lower string) string {
	return "names are lowercase, so " + typed + " became " + lower
}

// badFlags names a flag value that no manifest can hold, before any work is done.
func badFlags(deps env, opts *initman.Options) error {
	code := initman.BadGiven(opts)
	if code == "" {
		return nil
	}

	err := namedFlag(opts, code)
	if !opts.CI && code != manifest.CodeName && !deps.canPublish {
		return reworded{error: errUnsupported, text: err.Error()}
	}

	return err
}

func lowerName(opts *initman.Options) {
	if lower := strings.ToLower(opts.Name); lower != opts.Name {
		opts.Notes = append(opts.Notes, loweredNote(opts.Name, lower))
		opts.Name = lower
	}
}

// namedFlag blames the flag, not rattlery.json, for a value that came from one.
func namedFlag(given *initman.Options, err error) error {
	var code manifest.Code
	if !errors.As(err, &code) {
		return err
	}

	flag, found := map[manifest.Code]string{
		"NAME": flagName, "VERSION": flagVersion, "DESCRIPTION": flagDescription,
		"KEYWORDS": flagKeywords, "LICENSE": flagLicense, "TOOLCHAIN": flagToolchain,
	}[code]
	set := map[string]bool{
		flagName: given.Name != "", flagVersion: given.Version != "",
		flagDescription: given.Description != "", flagKeywords: given.Keywords != nil,
		flagLicense: given.License != "", flagToolchain: given.Toolchain != "",
	}

	if !found || !set[flag] {
		return err
	}

	return pack.RefusedFlag(flag, code) //nolint:wrapcheck // worded by pack
}

func printWritten(deps env, dir string, opts *initman.Options) {
	say.Printf(
		deps.stdout,
		"Wrote rattlery.json in %s\n  name        %s\n  version     %s\n  licence     %s\n"+
			"  toolchain   %s\n  description %s\n",
		shownFolder(dir),
		opts.Name,
		opts.Version,
		opts.License,
		opts.Toolchain,
		opts.Description,
	)
}

func shownFolder(dir string) string {
	if dir == "." {
		return "this folder"
	}

	return dir
}

func sayNew(deps env, name, dir string) {
	if name == "" && emptyFolder(dir) {
		warn(deps, []string{noProject(dir)})
	}
}

// reworded says text for err and keeps its exit code.
type reworded struct {
	error

	text string
}

func (r reworded) Error() string { return r.text }

func (r reworded) Unwrap() error { return r.error }

// initStop ends init on wrong usage, and with one line in a folder that holds nothing.
func initStop(dir, name string, ci bool, ready claims.Readiness, err error) error {
	switch {
	case errors.Is(err, errUsage):
		return err
	case err == nil, name != "", ci, !emptyFolder(dir):
		return nil
	}

	return reworded{
		error: append(blockedError{err}, ready.Blockers...),
		text:  noProject(dir),
	}
}

func noProject(dir string) string {
	return "there is no project in " + dir + " yet: rtly new <github.com/owner/name> starts one"
}

func initCmd(ctx context.Context, deps env, args []string) error {
	deps.put("written", false)

	if slices.Contains(args, flagAgents) {
		return initAgents(deps, args)
	}

	return initProject(ctx, deps, args)
}

func initProject(ctx context.Context, deps env, args []string) error {
	rest := slices.DeleteFunc(
		slices.Clone(args),
		func(arg string) bool { return arg == flagUpdateCI || arg == flagYes },
	)
	update := slices.Contains(args, flagUpdateCI)

	opts, dir, err := initTarget(ctx, rest, update)
	if err != nil {
		return err
	}

	opts.CI = opts.CI || update
	opts.Update = update
	opts.Newest = sync.OnceValue(newestToolchain(ctx, deps))

	move, goOn, err := planMove(ctx, deps, dir, opts, args)
	if err != nil || !goOn {
		return err
	}

	if move == nil && leftToSubfolders(deps, dir, args) {
		return nil
	}

	given := *opts

	defer sayFork(deps, dir, nil)

	write := ciWriterFor(args)

	if move == nil {
		return plainInit(ctx, deps, dir, opts, &given, write, args)
	}

	finishMove(ctx, deps, dir, opts, &given, write, move)

	return nil
}

// planMove names a bad flag value before any work, and else plans the move there is to make.
func planMove(
	ctx context.Context, deps env, dir string, opts *initman.Options, args []string,
) (*initman.Takeover, bool, error) {
	// With no --toolchain, --ci may still write the workflow, unless files would be moved first.
	bad := badFlags(deps, opts)
	mayWrite := opts.CI && !opts.Update && opts.Toolchain == ""

	if bad != nil && !mayWrite {
		warn(deps, opts.Notes)

		return nil, false, bad
	}

	var move *initman.Takeover

	if !opts.Update {
		planned, goOn, err := takeOver(ctx, deps, dir, args, bad)
		if err != nil || !goOn {
			return nil, false, err
		}

		move = planned
	}

	if move == nil && bad != nil {
		warn(deps, []string{bad.Error()})
	}

	return move, true, nil
}

func ciWriterFor(args []string) ciWriter {
	if slices.Contains(args, flagUpdateCI) {
		return initman.UpdateCI
	}

	return initman.WriteCI
}

func plainInit(
	ctx context.Context, deps env, dir string, opts, given *initman.Options, write ciWriter,
	args []string,
) error {
	defer sayAbsent(deps, dir)

	err := writeProject(ctx, deps, dir, opts, given, write)
	if err == nil && !slices.Contains(args, flagUpdateCI) {
		shareForInit(deps, []string{dir}, bazel.AddImport)
	}

	return err
}

// leftToSubfolders writes nothing at a root that only holds projects, unless a flag asks for it.
func leftToSubfolders(deps env, dir string, args []string) bool {
	asked := slices.ContainsFunc(args, func(arg string) bool {
		return arg != flagYes && strings.HasPrefix(arg, "-")
	})
	if asked || !initman.OnlyBelow(dir) {
		return false
	}

	say.Printf(deps.stdout, "Nothing was written in %s.\n", shownFolder(dir))

	return true
}

// finishMove states what the move carried over. It is done by now, so what publishing still lacks
// is listed and does not fail it.
func finishMove(
	ctx context.Context, deps env, dir string, opts, given *initman.Options, write ciWriter,
	move *initman.Takeover,
) {
	absent := manifestsMissing(move)

	writeSiblings(ctx, deps, move, given)
	own(move).Prefill(dir, opts)

	err := writeProject(ctx, deps, dir, opts, given, write)
	sayLeft(ctx, deps, dir, move, err)

	if err != nil && opts.CI {
		say.Printf(
			deps.stdout,
			"--ci is not done if no workflow is named above: run rtly init --ci again after that.\n",
		)
	}

	shared := shareMoved(deps, move)
	left := manifestsMissing(move)
	sayMoved(deps, move, slices.DeleteFunc(absent, func(file string) bool {
		return slices.Contains(left, file)
	}), shared)
}

func writeProject(
	ctx context.Context, deps env, dir string, opts, given *initman.Options,
	write ciWriter,
) error {
	fetchDeps(ctx, deps, dir)

	ready := readiness(ctx, deps, dir, opts)
	usePublishedName(ctx, deps, dir, opts)

	err := inferAsking(ctx, deps, dir, opts)
	dropLocalBlockers(deps, opts, &ready)

	dropPlatform(&ready, err)

	stop := initStop(dir, given.Name, opts.CI, ready, err)
	if stop != nil {
		return stop
	}

	warn(deps, opts.Notes)

	if err == nil {
		_, err = initman.Write(ctx, dir, opts)
	}

	if err != nil {
		sayNew(deps, given.Name, dir)

		err = initFailed(deps, opts, ready, namedFlag(given, err))

		return workflowAnyway(ctx, deps, dir, given, opts, write, err)
	}

	return finishInit(ctx, deps, dir, opts, ready, write)
}

func finishInit(
	ctx context.Context, deps env, dir string, opts *initman.Options, ready claims.Readiness,
	write ciWriter,
) error {
	// Where CI publishes and this machine cannot, a plain init names the same step as --ci.
	fromCI := !opts.CI && !deps.canPublish && initman.CITag(dir) != ""
	if fromCI {
		ready.Blockers = slices.DeleteFunc(ready.Blockers, func(blocker error) bool {
			return errors.Is(blocker, errUnsupported)
		})
	}

	deps.put("written", true)
	deps.put("folder", dir)
	deps.put("name", opts.Name)
	deps.put("version", opts.Version)
	sayWritten(ctx, deps, dir, opts, ready)

	// With --ci the workflow gets the compiler, so this machine needs none.
	if !opts.Update && !opts.CI {
		err := setUpCompiler(ctx, deps, dir)
		if err != nil {
			return err
		}
	}

	if !opts.CI {
		if fromCI {
			sayNext(ctx, deps, project{
				dir: dir, name: opts.Name, version: opts.Version, written: true,
			})
		}

		hintAgents(deps, dir)

		return nil
	}

	return writeCI(ctx, deps, dir, opts, write)
}

func sayWritten(
	ctx context.Context,
	deps env,
	dir string,
	opts *initman.Options,
	ready claims.Readiness,
) {
	printWritten(deps, dir, opts)

	listing := pack.NewListing(dir)
	warn(deps, listing.Notes())
	reportReadiness(deps, dir, opts, ready)
	warn(deps, depWarnings(ctx, listing))
}

type oldCIFile struct{ verb, rtly string }

// ciBefore says what stands where the workflow goes, before it is written.
func ciBefore(deps env, dir, host string) oldCIFile {
	found := oldCIFile{verb: wroteVerb, rtly: ""}

	target, err := initman.CIFile(dir, host)
	if err != nil {
		return found
	}

	warn(deps, linkWarnings(target.Root, target.File))

	file := filepath.Join(target.Root, target.File)

	_, err = os.Stat(file)
	if err == nil {
		found = oldCIFile{verb: "Updated", rtly: initman.PinnedRtly(file)}
	}

	return found
}

// Only --update-ci gets this far with a pin newer than the rtly that writes.
func warnOlder(deps env, had, release string) {
	if semver.Compare("v"+had, "v"+release) > 0 {
		warn(deps, []string{"the CI file ran a newer rtly and now runs an older one, v" + release})
	}
}

type ciWriter func(dir, host, release string) (string, error)

// hostFromName says where a project with no origin yet is going.
func hostFromName(opts *initman.Options) {
	switch {
	case opts.Host != "":
	case strings.HasPrefix(opts.Name, lock.ShortHost):
		opts.Host = "github"
	case initman.OnGitLab(opts.Name):
		opts.Host = "gitlab"
	default:
	}
}

func writeCI(
	ctx context.Context, deps env, dir string, opts *initman.Options, write ciWriter,
) error {
	release, err := workflowRelease(ctx, buildVersion())
	if err != nil {
		return err
	}

	hostFromName(opts)

	before := ciBefore(deps, dir, opts.Host)

	path, err := publishFile(dir, opts, release, write)
	if err == nil {
		path = pinChange(deps, filepath.Join(dir, path), before.rtly, release)
	}

	made, failed := sayWorkflow(deps, dir, before.verb, path, err)
	if failed == nil {
		addTestCI(deps, dir, opts, release, made)
	}

	sayLink(ctx, deps, dir, opts)

	if failed != nil {
		return failed
	}

	sayFromCI(deps, opts)

	prefix := initman.ReleasePrefix(dir)
	if plain := initman.PlainTag(ctx, dir); plain != "" && prefix != "" {
		say.Printf(
			deps.stdout,
			"A tag such as %s does not start rtly's workflow for %s. "+
				"Its tags look like %sv1.2.3 or %s1.2.3.\n",
			plain,
			shownFolder(dir),
			prefix,
			prefix,
		)
	}

	// Without a toolchain hash rattlery.json was not written, and the warning says what to do.
	if opts.Toolchain != "" && initman.Unpublishable(opts.Name) == "" {
		sayNext(ctx, deps, project{
			dir: dir, name: opts.Name, version: opts.Version, written: true,
		})
	}

	return nil
}

const (
	wroteVerb       = "Wrote"
	gitlabTestsNote = "It also runs the tests and proofs on merge requests and the default branch. " +
		"Publishing does not wait for them. To turn this off, remove the rtly-test job."
)

func publishFile(
	dir string,
	opts *initman.Options,
	release string,
	write ciWriter,
) (string, error) {
	if opts.Test && !opts.Update {
		if found := initman.Publisher(dir, opts.Host); found != "" {
			return "", fmt.Errorf("%s %w", found, initman.ErrCIPublishes)
		}
	}

	return write(dir, opts.Host, release)
}

// A test run never fails init: publishing works without it.
func addTestCI(deps env, dir string, opts *initman.Options, release, made string) {
	switch {
	case opts.Host != gitlabName && opts.Host != "github":
		return
	case made != wroteVerb && !opts.Test:
		say.Printf(deps.stdout, "rtly init --ci --test adds a run of the tests and proofs.\n")

		return
	case made == wroteVerb && opts.Host == gitlabName:
		say.Printf(deps.stdout, "%s\n", gitlabTestsNote)

		return
	default:
	}

	sayTestCI(deps, dir, opts, release)
}

func sayTestCI(deps env, dir string, opts *initman.Options, release string) {
	done, err := initman.WriteTestCI(dir, opts.Host, release)

	switch {
	case err != nil:
		warn(deps, []string{err.Error()})
	case done.File != "":
		say.Printf(deps.stdout, "Wrote %s: it runs the tests and proofs on pull requests and the "+
			"default branch. Publishing does not wait for it, and you can delete the file.\n",
			done.File)
	case done.Add != "":
		say.Printf(deps.stdout, "To run the tests and proofs on merge requests and the default "+
			"branch too, add this at the end of .gitlab-ci.yml:\n\n%s", done.Add)
	case opts.Test:
		say.Printf(deps.stdout, "%s already runs the tests, so it was left as it is.\n", done.Had)
	default:
	}
}

func sayWorkflow(deps env, dir, verb, path string, err error) (string, error) {
	switch {
	case errors.Is(err, initman.ErrCIHasJob), errors.Is(err, initman.ErrCIPublishes):
		say.Printf(deps.stdout, "%s.\n", err)
	case err != nil:
		warn(deps, initman.OldCI(dir))

		return "", err
	default:
		deps.put("workflow", path)
		say.Printf(deps.stdout, "%s %s\n", verb, path)

		return verb, nil
	}

	return "", nil
}

func pinChange(deps env, path, old, release string) string {
	if old == "" || old == release {
		return path
	}

	warnOlder(deps, old, release)

	return path + ": rtly v" + old + " to v" + release
}

func sayLink(ctx context.Context, deps env, dir string, opts *initman.Options) {
	space := initman.GitLabSpace(ctx, dir)
	owner, _ := lock.SplitName(strings.ToLower(opts.Name))
	scope := manifest.Account(owner)

	if opts.Host != gitlabName || space == "" || scope == "" ||
		!strings.HasPrefix(strings.ToLower(opts.Name), lock.ShortHost) {
		return
	}

	say.Printf(
		deps.stdout,
		"Once, on your own machine: rtly link gitlab %s %s. The job is refused "+
			"until then, and %s must be your GitHub login or an organisation you run.\n",
		space,
		scope,
		scope,
	)
}

func sayFromCI(deps env, opts *initman.Options) {
	if opts.Host == gitlabName && initman.OnGitLab(opts.Name) {
		say.Printf(
			deps.stdout,
			"Run rtly yank and rtly deprecate from a job in this project's CI, not from a laptop.\n",
		)
	}
}

// tagWithoutCI tells whether tag exists and no pipeline in its commit publishes.
func tagWithoutCI(ctx context.Context, dir, tag string) bool {
	ref := "refs/tags/" + tag

	_, err := pack.Git(ctx, dir, "rev-parse", "-q", "--verify", ref)
	if err != nil {
		return false
	}

	_, err = pack.Git(ctx, dir, "grep", "-q", "-F", "-e", "rtly publish",
		"-e", "rattlery.dev/ci/gitlab/publish-", ref, "--",
		":/.github/workflows", ":/.gitlab-ci.yml")

	var exit *exec.ExitError

	// A partial clone lacks file contents: git grep then also exits 1, with a message.
	return errors.As(err, &exit) && exit.ExitCode() == 1 && len(exit.Stderr) == 0
}

var releaseVersion = regexp.MustCompile(`^v?(\d+\.\d+\.\d+)$`)

// workflowRelease is the rtly that writes the workflow, or the newest release for a local build.
func workflowRelease(ctx context.Context, own string) (string, error) {
	if found := releaseVersion.FindStringSubmatch(own); found != nil {
		return found[1], nil
	}

	lookup, cancel := context.WithTimeout(ctx, releaseWait)
	defer cancel()

	return selfupdate.Latest(lookup, releaseBase()) //nolint:wrapcheck // worded by selfupdate
}

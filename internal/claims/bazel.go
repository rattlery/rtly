package claims

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/core/archive"
	core "github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

const (
	bazelTool    = "bazel"
	CannotFindCC = "Cannot find gcc or CC"
	noCC         = "Rattle builds need a C compiler, install gcc " +
		"(Debian and Ubuntu: sudo apt install gcc, Fedora: sudo dnf install gcc)"
	tailBytes  = 2000
	stopWait   = 30 * time.Second
	moduleFile = "MODULE.bazel"

	// BazelVersion is the one the toolchain is built and re-checked with.
	BazelVersion = "9.3.1"
	BazelInstall = "install Bazelisk (https://github.com/bazelbuild/bazelisk/releases) as bazel"
	// Core starts the scope of a claim in a library that sets proved = False with these words.
	notProved    = "not proved:"
	wholeLibrary = "::*"
	cannotCheck  = ". The hub cannot check a library with that setting yet: remove it only if " +
		"the library still proves without it, or tell us at " + issuesURL
)

var (
	ErrNoBazel = errors.New(
		"bazel is not on PATH: " + BazelInstall + "; publish needs x86-64 Linux",
	)
	ErrBuild = core.ErrBuild
)

func buildFiles() []string { return bazel.BuildNames() }

type Runner func(ctx context.Context, root string, args ...string) error

func IsBazel(dir string) bool {
	return HasLibrary(dir)
}

func ExecBazel(ctx context.Context, root string, args ...string) error {
	tool, err := exec.LookPath(bazelTool)
	if err != nil {
		return ErrNoBazel
	}

	watch := Watched(ctx)
	argv := Args(root, watch.over(args))
	cmd := exec.CommandContext(ctx, tool, argv...) //nolint:gosec // path from LookPath

	var out bytes.Buffer

	cmd.Dir, cmd.Stdout, cmd.Stderr = root, &out, &out
	// Bazel's server goes on writing when its client is killed, and ends the command on an interrupt.
	cmd.Cancel = func() error {
		if cmd.Process.Signal(os.Interrupt) != nil {
			return cmd.Process.Kill()
		}

		return nil
	}
	cmd.WaitDelay = stopWait

	err = cmd.Run()

	watch.Said(args, out.String())

	if err != nil {
		if strings.Contains(out.String(), CannotFindCC) {
			return refusal{cause: ErrBuild, text: noCC}
		}

		text, part := tail(strings.TrimSpace(out.String())), "The end of its output"
		if first := FirstError(out.String()); first != "" {
			text, part = first, "Its first error"
		}

		if strings.Contains(out.String(), "no such package '@@rattle+//") {
			text += "\n" + lackingPackage()
		}

		failed := refusal{
			cause: fmt.Errorf("%w: %w", ErrBuild, err),
			text: fmt.Sprintf(
				"The Bazel build failed. %s is below. To see all of it, run: bazel %s\n%v: %s",
				part,
				say.Clean(strings.Join(args, " ")),
				err,
				text,
			),
		}

		return withTests(failed, err, out.String())
	}

	return nil
}

func withTests(failed, ran error, out string) error {
	exit, ok := errors.AsType[*exec.ExitError](ran)
	if !ok {
		return failed
	}

	if names := TestsFailed(exit.ExitCode(), out); len(names) > 0 {
		return testsError{error: failed, names: names}
	}

	return failed
}

// Rattle and antt report an error as a block that a blank line ends.
var errorBlock = regexp.MustCompile(`(?m)^error(?:\[\w+\])?: .*(?:\n[^\n]*\S[^\n]*){0,20}`)

const (
	bazelTestsFailed = 3
	bazelTestVerb    = "test"
)

// A test that timed out or failed is named in the progress lines and in the summary.
var testNotPassed = regexp.MustCompile(
	`(?m)^(?:(?:FAIL|TIMEOUT): (//\S+) |(//\S+)\s+(?:\(cached\) )?(?:FAILED in|TIMEOUT in))`,
)

// TestsFailed names the tests of a build that exits as one does when only tests failed, or nothing.
func TestsFailed(exit int, out string) []string {
	if exit != bazelTestsFailed {
		return nil
	}

	var names []string

	for _, match := range testNotPassed.FindAllStringSubmatch(strings.ReplaceAll(out, "\r", ""), -1) {
		if name := say.Clean(match[1] + match[2]); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	return names
}

// TestsNote says that the proofs stand although tests did not pass.
func TestsNote(names []string) string {
	return "These tests did not pass: " + strings.Join(names, ", ")
}

type testsError struct {
	error

	names []string
}

func (e testsError) Unwrap() error { return e.error }

var errorLine = regexp.MustCompile(`(?m)^ERROR: .*$`)

// FirstError gives the first error in the output, with its goal and file, under
// Bazel's line that names the target, or nothing.
func FirstError(out string) string {
	out = strings.ReplaceAll(out, "\r", "")

	found := errorBlock.FindStringIndex(out)
	if found == nil {
		return ""
	}

	first := out[found[0]:found[1]]

	first += goalBelow(first, out[found[1]:])
	if above := errorLine.FindAllString(out[:found[0]], -1); len(above) > 0 {
		return above[len(above)-1] + "\n" + first
	}

	return first
}

var goalLine = regexp.MustCompile(`(?m)^ {4}goal .*$`)

// goalBelow is the failed goal when a long context pushed it out of the block.
func goalBelow(block, rest string) string {
	rest, _, _ = strings.Cut(rest, "\n\n")

	goal := goalLine.FindString(rest)
	if goal == "" || goalLine.MatchString(block) {
		return ""
	}

	return "\n      ...\n" + goal
}

// Args ignores every rc file, as the hub's checker does, and keeps the workspace's registries and
// Rust channel: a project whose toolchain is nightly only has none without it.
func Args(root string, args []string) []string {
	out := []string{"--ignore_all_rc_files", args[0]}

	raw, _ := os.ReadFile(filepath.Join(root, ".bazelrc")) //nolint:errcheck,gosec // optional

	for line := range strings.Lines(string(raw)) {
		line = strings.TrimSpace(line)
		if flag, found := strings.CutPrefix(line, "common --registry="); found {
			out = append(out, "--registry="+flag)
		}

		if flag := channelLine.FindStringSubmatch(line); flag != nil {
			out = append(out, flag[1])
		}
	}

	return append(out, args[1:]...)
}

var channelLine = regexp.MustCompile(
	`^(?:build|common)\s+(--@rules_rust//rust/toolchain/channel=\w+)(?:\s|$)`,
)

// tail keeps the end of the output, and the first failed target when that was cut off.
func tail(text string) string {
	end := text[max(0, len(text)-tailBytes):]

	failed := failedTarget.FindString(text)
	if failed != "" && !strings.Contains(end, failed) {
		return failed + "\n" + end
	}

	return end
}

func FromSource(dir, hash string) ([]byte, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrBad, err)
	}

	if isToolchain(abs) {
		bundle, standardErr := core.Published(core.ToolchainPackage, abs, newVersion())
		if standardErr != nil {
			return nil, standardErr //nolint:wrapcheck // core wraps its own errors
		}

		return bundle.Unbuilt(hash) //nolint:wrapcheck // core wraps its own errors
	}

	listing := pack.NewListing(abs)
	if !libraryIn(listing) {
		return Empty(hash)
	}

	bundle, err := shipped(listing)
	if err != nil {
		return nil, plain(err)
	}

	if len(bundle.Libraries) == 0 {
		return Empty(hash)
	}

	return bundle.Unbuilt(hash) //nolint:wrapcheck // core wraps its own errors
}

// newVersion judges as the hub judges a version it has not seen yet.
func newVersion() core.Options {
	return core.Options{StatedNames: true, RepoRules: true, Sources: nil}
}

type Report struct {
	Claims    []byte
	Libraries []string
	Warnings  []string
	// TestsFailed names the tests that did not pass although every proof did.
	TestsFailed []string
}

// Warnings says in plain words which libraries are not claimed, and why.
func Warnings(dir string) []string {
	abs, err := filepath.Abs(dir)
	if err != nil || isToolchain(abs) {
		return nil
	}

	listing := pack.NewListing(abs)
	if !namesLibrary(listing) {
		return nil
	}

	bundle, err := shipped(listing)
	if err != nil {
		return nil
	}

	return leftOut(bundle.Warnings)
}

func leftOut(warnings []string) []string {
	leads := strings.NewReplacer(
		core.ErrBad.Error()+": ", "",
		core.ErrRefused.Error()+": ", "",
		core.ErrBuild.Error()+": ", "",
	)

	var out []string

	for _, warning := range warnings {
		text := leads.Replace(warning)
		if strings.Contains(text, "which the hub does not take") {
			text += cannotCheck
		}

		if !slices.Contains(out, text) {
			out = append(out, text)
		}
	}

	return out
}

func GatherBazel(ctx context.Context, dir string, run Runner) (Report, error) {
	report, err := bazelReport(ctx, dir, run)
	if err != nil {
		return report, plain(err)
	}

	return report, nil
}

func bazelReport(ctx context.Context, dir string, run Runner) (Report, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Report{}, fmt.Errorf("%w: %w", core.ErrBad, err)
	}

	root, err := core.Workspace(abs)
	if err != nil {
		root = abs
	}

	undo := traces(root)
	defer undo()

	if isToolchain(abs) {
		return gatherStandard(ctx, abs, run)
	}

	return gatherAll(ctx, abs, run)
}

func gatherAll(ctx context.Context, abs string, run Runner) (Report, error) {
	root, err := core.Workspace(abs)
	if err != nil {
		return Report{}, err //nolint:wrapcheck // core wraps its own errors
	}

	listing := pack.NewListing(abs)

	bundle, err := shipped(listing)
	if err != nil {
		return Report{}, err
	}

	// The axioms of several libraries are read from the workspace root alone.
	if root != abs && len(bundle.Libraries) > 1 {
		return Report{}, fmt.Errorf(
			"%w: several libraries need MODULE.bazel in the package folder: "+
				"move rattlery.json to %s and run rtly there", core.ErrBad, root)
	}

	with, err := compilerFor(root)
	if err != nil {
		return Report{}, err
	}

	plans := slices.Concat(bundle.Libraries, unclaimedPlans(listing, bundle.Libraries))

	tests, err := prove(ctx, run, root, abs, with.flags, plans)
	if err == nil {
		err = buildOverSetting(ctx, run, root, abs, with.flags, &bundle)
	}

	if err != nil {
		return Report{}, err
	}

	report, err := reported(&bundle, root, abs, with.hash)
	report.TestsFailed = tests

	return report, err
}

func reported(bundle *core.Bundle, root, abs, hash string) (Report, error) {
	if len(bundle.Libraries) == 0 {
		raw, emptyErr := Empty(hash)

		return Report{
			Claims: raw, Libraries: nil, Warnings: leftOut(bundle.Warnings), TestsFailed: nil,
		}, emptyErr
	}

	raw, err := builtClaims(bundle, root, abs, hash)
	if err != nil {
		return Report{}, err
	}

	report := Report{
		Claims: raw, Libraries: nil, Warnings: leftOut(bundle.Warnings), TestsFailed: nil,
	}
	if len(bundle.Libraries) > 1 {
		report.Libraries = summary(bundle.Libraries)
	}

	return report, nil
}

// unclaimedPlans gives the libraries that read alone but are not claimed: they are still built.
func unclaimedPlans(listing *pack.Listing, claimed []core.Plan) []core.Plan {
	abs := listing.Dir

	found, err := layoutOf(listing)
	if err != nil {
		return nil
	}

	var out []core.Plan

	for _, folder := range found.claimed {
		pkg := strings.TrimPrefix(folder, ".")

		if slices.ContainsFunc(claimed, func(plan core.Plan) bool { return plan.Package == pkg }) {
			continue
		}

		plan, planErr := core.Bazel(filepath.Join(abs, filepath.FromSlash(folder)))
		if planErr == nil {
			plan.Package = pkg
			out = append(out, plan)
		}
	}

	return out
}

var noBuildFile = regexp.MustCompile(`//([\w.+/-]*) has no BUILD file`)

// outsideFolder rewords core's line on a package that is in the workspace but not in abs.
func outsideFolder(abs, text string) string {
	root, err := core.Workspace(abs)
	if err != nil || root == abs {
		return text
	}

	return noBuildFile.ReplaceAllStringFunc(text, func(found string) string {
		pkg := noBuildFile.FindStringSubmatch(found)[1]
		dir := filepath.Join(root, filepath.FromSlash(pkg))

		rel, relErr := filepath.Rel(abs, dir)
		if relErr != nil || !core.IsBazel(dir) {
			return found
		}

		if filepath.IsLocal(rel) {
			return "//" + pkg + " is inside the package folder, but its label is written from " + root +
				": the package is published as its own root, so the hub cannot follow it (to claim " +
				"this proof, add MODULE.bazel to " + abs + " and write the labels from there)"
		}

		return "//" + pkg + " is outside the package folder, so " + Unbuildable +
			" (publish that folder first, add it with rtly add and use its label, or move " +
			"rattlery.json to " + root + " and run rtly there)"
	})
}

// builtClaims reads the axioms from where the build put them: core looks for them as if the
// package folder were the workspace, so below it they are copied to such a place first.
func builtClaims(bundle *core.Bundle, root, abs, hash string) ([]byte, error) {
	if root == abs {
		return bundle.Claims(root, hash) //nolint:wrapcheck // core wraps its own errors
	}

	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrBad, err)
	}

	out, err := os.MkdirTemp("", "rtly-axioms-")
	if err != nil {
		return nil, fmt.Errorf("make work folder: %w", err)
	}

	defer os.RemoveAll(out) //nolint:errcheck // a leftover temp folder is harmless

	for idx := range bundle.Libraries {
		plan := &bundle.Libraries[idx]
		name := filepath.Join(filepath.FromSlash(plan.Package), plan.Library+".verdict.axioms")

		built := filepath.Join(root, "bazel-bin", rel, name)

		raw, readErr := os.ReadFile(built)
		if readErr != nil {
			continue
		}

		target := filepath.Join(out, "bazel-bin", name)

		err = errors.Join(
			os.MkdirAll(filepath.Dir(target), buildDirPerm),
			os.WriteFile(target, raw, programPerm), //nolint:gosec // inside the work folder
		)
		if err != nil {
			return nil, fmt.Errorf("copy the axioms: %w", err)
		}
	}

	return bundle.Claims(out, hash) //nolint:wrapcheck // core wraps its own errors
}

type layout struct {
	claimed, samples, nested []string
}

func modulesBelow(files []pack.File) []string {
	var folders []string

	for _, file := range files {
		if folder := path.Dir(file.Path); folder != "." && path.Base(file.Path) == moduleFile {
			folders = append(folders, folder)
		}
	}

	return folders
}

func libraryFolders(abs string, files []pack.File, holds func(string) bool) []string {
	var folders []string

	for _, file := range files {
		folder := path.Dir(file.Path)
		if slices.Contains(buildFiles(), path.Base(file.Path)) &&
			!slices.Contains(folders, folder) &&
			holds(filepath.Join(abs, filepath.FromSlash(folder))) {
			folders = append(folders, folder)
		}
	}

	return folders
}

// layoutOf sorts the folders the package ships: nested modules are never claimed, and samples
// only when there is no other library.
func layoutOf(listing *pack.Listing) (layout, error) { return layoutBy(listing, core.IsBazel) }

func layoutBy(listing *pack.Listing, holds func(folder string) bool) (layout, error) {
	abs := listing.Dir

	files, err := listing.Sources()
	if err != nil {
		return layout{}, err //nolint:wrapcheck // worded by pack
	}

	var out layout

	out.nested = modulesBelow(files)
	libraries := libraryFolders(abs, files, holds)

	libraries = slices.DeleteFunc(libraries, func(folder string) bool {
		return within(folder, out.nested)
	})

	for _, folder := range libraries {
		if sample(folder) {
			out.samples = append(out.samples, folder)
		} else {
			out.claimed = append(out.claimed, folder)
		}
	}

	if len(out.claimed) == 0 {
		out.claimed, out.samples = out.samples, nil
	}

	return out, nil
}

// core refuses the bazel-* links, so it plans a copy of the files the package ships. The bundle
// keeps its warnings when core refuses it.
func shipped(listing *pack.Listing) (core.Bundle, error) {
	root := listing.Dir

	tree, err := os.MkdirTemp("", "rtly-claims-")
	if err != nil {
		return core.Bundle{}, fmt.Errorf("make work folder: %w", err)
	}

	defer os.RemoveAll(tree) //nolint:errcheck // a leftover temp folder is harmless

	err = listing.CopyTree(tree)
	if err != nil {
		return core.Bundle{}, err //nolint:wrapcheck // worded by pack
	}

	err = pack.StateDeps(root, tree)
	if err != nil {
		return core.Bundle{}, err //nolint:wrapcheck // worded by pack
	}

	opts := newVersion()
	opts.Sources = dependencyFolders(root)

	bundle, err := core.Package(tree, opts)
	for idx := range bundle.Warnings {
		bundle.Warnings[idx] = outsideFolder(root, bundle.Warnings[idx])
	}

	noteUnchecked(&bundle, tree, opts.Sources)

	if err != nil {
		err = refusal{cause: err, text: outsideFolder(root, err.Error())}
	}

	if warnings := unclaimable(listing, bundle.Warnings, err); warnings != nil {
		return core.Bundle{
			Libraries: nil, Properties: nil, Unproved: nil, Warnings: warnings, Unchecked: nil,
			TestOnly: nil,
		}, nil
	}

	err = withUnread(root, err)

	if err != nil && strings.Contains(err.Error(), "Bazel would obey the file") {
		err = fmt.Errorf("%w: remove that file from the package and run again", err)
	}

	return bundle, err
}

// Cargo's build script alone sets OUT_DIR, so Bazel cannot compile such an include!.
var cargoInclude = regexp.MustCompile(
	`\binclude!\s*\(\s*concat!\s*\(\s*env!\s*\(\s*"OUT_DIR"\s*\)\s*,\s*"[^"]*"\s*\)\s*\)`,
)

var otherInclude = regexp.MustCompile(`\binclude\b\s*(?:!|as\b)|#\s*!?\s*\[[^\]]*\bpath\s*=`)

func onlyCargoIncludes(file string) bool {
	raw, err := os.ReadFile(file) //nolint:gosec // inside the copy of the package
	if err != nil || !cargoInclude.Match(raw) {
		return false
	}

	return !otherInclude.Match(cargoInclude.ReplaceAll(raw, nil))
}

// noteUnchecked takes what core did not read: source files, and dependencies as "name version".
func noteUnchecked(bundle *core.Bundle, root string, sources map[string]string) {
	if len(bundle.Libraries) == 0 {
		return
	}

	var unread, steps []string

	for _, one := range bundle.Unchecked {
		name, version, isDep := strings.Cut(one, " ")
		if !isDep && onlyCargoIncludes(filepath.Join(root, filepath.FromSlash(one))) {
			continue
		}

		unread = append(unread, one)

		if step := toRead(name, version, sources); isDep && step != "" {
			steps = append(steps, step)
		}
	}

	if len(unread) == 0 {
		return
	}

	text := "not looked into for foreign code: " + strings.Join(unread, ", ") +
		", so memory safety may rest on it without saying so"

	if len(steps) > 0 {
		slices.Sort(steps)
		text += ". To have the missing packages read, run " +
			strings.Join(slices.Compact(steps), ", then ") + ", then run this again"
	}

	bundle.Warnings = append(bundle.Warnings, text)
}

// toRead is the command that brings a dependency here, or "" when it is installed.
func toRead(name, version string, sources map[string]string) string {
	if sources[name] == "" {
		return "rtly add " + lock.Moved(name) + "@" + version
	}

	_, err := os.Stat(filepath.Join(sources[name], archive.ManifestName))
	if err != nil {
		return "rtly fetch"
	}

	return ""
}

func dependencyFolders(root string) map[string]string {
	out := map[string]string{}

	file, err := lock.Read(root)
	if err != nil {
		return out
	}

	for idx := range file.Packages {
		row := &file.Packages[idx]
		folder := filepath.Dir(pack.InstalledManifest(root, row))
		out[row.Name] = folder

		if short := lock.ShortName(row.Name); lock.Moved(short) == row.Name {
			out[short] = folder
		}
	}

	return out
}

// unclaimable gives the warnings of a package that publishes without proofs, or nil.
func unclaimable(listing *pack.Listing, warnings []string, err error) []string {
	if reasons := untakenOnly(warnings, err); reasons != nil && everyLibraryNamed(listing) {
		return untakenWarning(reasons)
	}

	// A library that reads well alone is accepted without claims: the hub cannot check it either.
	if errors.Is(err, core.ErrRefused) {
		if why, ok := readsAlone(listing, err); ok {
			return append(warnings, why)
		}
	}

	return nil
}

const (
	// anyOfThe marks a package whose libraries cannot be planned one folder at a time.
	anyOfThe        = "no proofs are claimed for any of the libraries "
	goesOutUnproved = "no proofs are claimed, since every library that can be claimed " +
		"sets proved = False"
)

// Unsupported is in the warning for a package published without proofs over a build setting.
const Unsupported = "Rattlery's checker does not support"

var untakenSetting = regexp.MustCompile(
	`the rattle_library (\S+) sets (\w+), which the hub does not take`,
)

// buildOverSetting builds every library where none of bundle is claimed, and a setting, proved =
// False or a folder of several libraries may leave some of them out of the plans.
func buildOverSetting(
	ctx context.Context, run Runner, root, abs string, flags []string, bundle *core.Bundle,
) error {
	overSetting := slices.ContainsFunc(bundle.Warnings, func(warning string) bool {
		return strings.Contains(warning, Unsupported) || strings.HasPrefix(warning, anyOfThe) ||
			warning == goesOutUnproved
	})
	if len(bundle.Libraries) != 0 || !overSetting {
		return nil
	}

	return buildUnchecked(ctx, run, root, abs, flags)
}

// untakenOnly gives the refusals when a build setting is why every library was refused.
func untakenOnly(warnings []string, err error) []string {
	if !errors.Is(err, core.ErrRefused) {
		return nil
	}

	// core names a single library in the error alone.
	if len(warnings) == 0 {
		warnings = []string{err.Error()}
	}

	if slices.ContainsFunc(warnings, func(warning string) bool {
		return !untakenSetting.MatchString(warning)
	}) {
		return nil
	}

	return warnings
}

func untakenWarning(warnings []string) []string {
	found := make([]string, 0, len(warnings))

	for _, warning := range warnings {
		match := untakenSetting.FindStringSubmatch(warning)
		found = append(found, match[2]+" of the library "+match[1])
	}

	return []string{
		"the package publishes, but its page will show no proofs, since " + Unsupported +
			" " + strings.Join(found, ", ") + " yet: with such a setting a build can pass without " +
			"proving what it claims",
	}
}

// OutsideRepos names the repositories from another registry that the libraries depend on.
func OutsideRepos(dir string) []string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}

	var repos []string

	for _, library := range sourceLibraries(pack.NewListing(abs)) {
		repos = append(repos, library.repos...)
	}

	raw, _ := os.ReadFile(filepath.Join(abs, "MODULE.bazel")) //nolint:errcheck,gosec // may be none
	own := bazel.ReadModule(string(raw)).Repo

	slices.Sort(repos)

	return slices.DeleteFunc(slices.Compact(repos), func(repo string) bool {
		return repo == own || repo == "rattle" || repo == "" || strings.HasPrefix(repo, "@") ||
			strings.HasPrefix(repo, "rtly_")
	})
}

type foldersRead struct {
	names, aside []string
	grouped      bool
	// unproved counts the folders where every library sets proved = False.
	folders, unproved int
}

func readFolders(listing *pack.Listing) (foldersRead, bool) {
	var out foldersRead

	found, err := layoutOf(listing)
	if err != nil {
		return out, false
	}

	out.folders = len(found.claimed)

	for _, folder := range found.claimed {
		dir := filepath.Join(listing.Dir, filepath.FromSlash(folder))

		here, err := core.Libraries(dir)
		// Core gives ErrBuild for libraries that read well and are all left unproved.
		if errors.Is(err, core.ErrBuild) && !onlyByHand(dir) {
			here, err = namesIn(dir), nil
			out.unproved++
		}

		switch {
		case err == nil:
			out.names = append(out.names, here...)
			out.grouped = out.grouped || len(here) > 1
		case onlyByHand(dir):
			out.aside = append(out.aside, "those in "+folder)
		default:
			return out, false
		}
	}

	return out, len(out.names) > 0 || out.unproved > 0
}

// readsAlone says why a package whose libraries each read well alone goes out without proofs.
func readsAlone(listing *pack.Listing, refused error) (string, bool) {
	found, ok := readFolders(listing)

	switch {
	case !ok:
		return "", false
	case found.unproved == found.folders:
		// Core exports no error for this refusal, so its words are all there is to tell it by.
		return goesOutUnproved, everyLibraryNamed(listing) &&
			strings.Contains(refused.Error(), "sets proved = False, so nothing is proved")
	case !found.grouped && len(found.aside) == 0 && found.unproved == 0:
		return "no proofs are claimed, since the hub cannot check them: " + refused.Error(), true
	case !everyLibraryNamed(listing):
		return "", false
	}

	names := say.Clean(strings.Join(slices.Concat(found.names, found.aside), ", "))

	return anyOfThe + names + ", since the hub cannot check this package: " + refused.Error(), true
}

func prove(
	ctx context.Context,
	run Runner,
	root, abs string,
	flags []string,
	plans []core.Plan,
) ([]string, error) {
	if len(plans) == 0 {
		return nil, nil
	}

	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrBad, err)
	}

	var targets, tests []string

	libraries := map[string]string{}

	for idx := range plans {
		plan := plans[idx]

		plan.Package = strings.TrimPrefix(path.Join(filepath.ToSlash(rel), plan.Package), ".")
		for _, target := range recheck.BazelTargets(&plan) {
			libraries[target] = plan.Library
			targets = append(targets, target)
		}

		tests = append(tests, plan.Tests...)
	}

	verb := recheck.BazelVerb(&core.Plan{
		Library: "", Package: "", Tests: tests, Properties: nil, Unproved: nil, Axioms: nil,
		Unchecked: nil,
	})

	err = run(ctx, root, slices.Concat([]string{verb}, flags, targets)...)
	if failed, ok := errors.AsType[testsError](err); ok && verb == bazelTestVerb {
		return failed.names, nil
	}

	if err != nil && len(plans) > 1 {
		return nil, named(err, libraries)
	}

	return nil, err
}

var failedTarget = regexp.MustCompile(
	`ERROR: [^\n]*?(//[\w.+/-]*:[\w-]+)|(//[\w.+/-]*:[\w-]+)\s+FAILED`,
)

func named(err error, libraries map[string]string) error {
	for _, match := range failedTarget.FindAllStringSubmatch(err.Error(), -1) {
		if library, found := libraries[match[1]+match[2]]; found {
			return fmt.Errorf("library %s: %w", say.Clean(library), err)
		}
	}

	return err
}

func summary(plans []core.Plan) []string {
	lines := make([]string, 0, len(plans))

	for idx := range plans {
		plan, proved := &plans[idx], 0

		if len(plan.Properties) > 0 && strings.HasPrefix(plan.Properties[0].Scope, notProved) {
			lines = append(lines, plan.Library+": not proved (proved = False)")

			continue
		}

		for _, prop := range plan.Properties {
			if prop.Status == statusProved {
				proved++
			}
		}

		line := fmt.Sprintf("%s: %d of %d proved", plan.Library, proved, len(plan.Properties))
		if len(plan.Unproved) > 0 {
			line += ", unproved modules: " + strings.Join(plan.Unproved, ", ")
		}

		lines = append(lines, line)
	}

	return lines
}

func lackingPackage() string {
	if agent.LocalCompiler() {
		return "Your Rattle build lacks a package this build needs. Build a newer one, then " + SetOwn
	}

	return "The installed toolchain lacks a package this build needs. " +
		"Get the newest one with: rtly toolchain install"
}

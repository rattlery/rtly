package claims

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/pack"
)

const (
	bazelTool = "bazel"
	noCC      = "Rattle builds need a C compiler, install gcc " +
		"(Debian and Ubuntu: sudo apt install gcc, Fedora: sudo dnf install gcc)"
	tailBytes  = 2000
	moduleFile = "MODULE.bazel"

	BazelInstall = "install Bazel 9.3.1 from https://github.com/bazelbuild/bazel/releases/tag/9.3.1"
	// Core starts the scope of a claim in a library that sets proved = False with these words.
	notProved    = "not proved:"
	wholeLibrary = "::*"
)

var (
	ErrNoBazel = errors.New(
		"bazel is not on PATH: " + BazelInstall + "; publish needs x86-64 Linux",
	)
	ErrBuild = core.ErrBuild
)

func buildFiles() []string { return []string{"BUILD.bazel", "BUILD"} }

type Runner func(ctx context.Context, root string, args ...string) error

func IsBazel(dir string) bool {
	return HasLibrary(dir)
}

func ExecBazel(ctx context.Context, root string, args ...string) error {
	bazel, err := exec.LookPath(bazelTool)
	if err != nil {
		return ErrNoBazel
	}

	cmd := exec.CommandContext(ctx, bazel, Args(root, args)...) //nolint:gosec // path from LookPath

	var out bytes.Buffer

	cmd.Dir, cmd.Stdout, cmd.Stderr = root, &out, &out

	err = cmd.Run()
	if err != nil {
		if strings.Contains(out.String(), "Cannot find gcc or CC") {
			return refusal{cause: ErrBuild, text: noCC}
		}

		text := tail(strings.TrimSpace(out.String()))

		return refusal{
			cause: fmt.Errorf("%w: %w", ErrBuild, err),
			text: fmt.Sprintf(
				"The Bazel build failed, so nothing was published. The end of its output "+
					"is below. To see all of it, run: bazel %s\n%v: %s",
				strings.Join(args, " "),
				err,
				text,
			),
		}
	}

	return nil
}

// Args ignores every rc file, as the hub's checker does, and keeps the workspace's registries.
func Args(root string, args []string) []string {
	out := []string{"--ignore_all_rc_files", args[0]}

	raw, _ := os.ReadFile(filepath.Join(root, ".bazelrc")) //nolint:errcheck,gosec // optional

	for line := range strings.Lines(string(raw)) {
		if flag, found := strings.CutPrefix(strings.TrimSpace(line), "common --registry="); found {
			out = append(out, "--registry="+flag)
		}
	}

	return append(out, args[1:]...)
}

// tail keeps the end of the output, and the first failed target when that was cut off.
func tail(text string) string {
	end := text[max(0, len(text)-tailBytes):]

	failed := failedTarget.FindString(text)
	if failed != "" && !strings.Contains(end, failed) {
		return failed + "\n" + end
	}

	return end
}

func FromSource(dir, hash, folder string) ([]byte, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", core.ErrBad, err)
	}

	if isToolchain(abs) {
		bundle, standardErr := core.Published(core.ToolchainPackage, abs)
		if standardErr != nil {
			return nil, standardErr //nolint:wrapcheck // core wraps its own errors
		}

		return bundle.Unbuilt(hash) //nolint:wrapcheck // core wraps its own errors
	}

	if !HasSource(abs) {
		return Empty(hash)
	}

	if folder != "" {
		_, plan, planErr := PackageIn(abs, "", folder)
		if planErr != nil {
			return nil, planErr
		}

		return plan.Unbuilt(hash) //nolint:wrapcheck // core wraps its own errors
	}

	plan, _, err := lone(abs)
	if err != nil {
		return nil, err
	}

	if plan != nil {
		return plan.Unbuilt(hash) //nolint:wrapcheck // core wraps its own errors
	}

	bundle, err := shipped(abs)
	if err != nil {
		return nil, err
	}

	return bundle.Unbuilt(hash) //nolint:wrapcheck // core wraps its own errors
}

type Report struct {
	Claims    []byte
	Libraries []string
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

	if isToolchain(abs) {
		return gatherStandard(ctx, abs, run)
	}

	plan, folder, err := lone(abs)
	if err != nil {
		return Report{}, err
	}

	if plan != nil {
		return gatherOne(ctx, folder, plan, run)
	}

	return gatherAll(ctx, abs, run)
}

func gatherOne(ctx context.Context, dir string, plan *core.Plan, run Runner) (Report, error) {
	root, err := core.Workspace(dir)
	if err != nil {
		return Report{}, err //nolint:wrapcheck // core wraps its own errors
	}

	with, err := compilerFor(root)
	if err != nil {
		return Report{}, err
	}

	err = prove(ctx, run, root, dir, with.flags, []core.Plan{*plan})
	if err != nil {
		return Report{}, err
	}

	raw, err := plan.Claims(root, with.hash)

	return Report{Claims: raw, Libraries: nil}, err //nolint:wrapcheck // core wraps its own errors
}

func gatherAll(ctx context.Context, abs string, run Runner) (Report, error) {
	root, err := core.Workspace(abs)
	if err != nil {
		return Report{}, err //nolint:wrapcheck // core wraps its own errors
	}

	// core reads the axioms of a bundle from a path that only holds at the workspace root.
	if root != abs {
		return Report{}, fmt.Errorf(
			"%w: several libraries need MODULE.bazel in the package folder: "+
				"move rattlery.json to %s and run rtly there", core.ErrBad, root)
	}

	bundle, err := shipped(root)
	if err != nil {
		return Report{}, err
	}

	with, err := compilerFor(root)
	if err != nil {
		return Report{}, err
	}

	err = prove(ctx, run, root, root, with.flags, bundle.Libraries)
	if err != nil {
		return Report{}, err
	}

	raw, err := bundle.Claims(root, with.hash)
	if err != nil {
		return Report{}, err //nolint:wrapcheck // core wraps its own errors
	}

	report := Report{Claims: raw, Libraries: nil}
	if len(bundle.Libraries) > 1 {
		report.Libraries = summary(bundle.Libraries)
	}

	return report, nil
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

func libraryFolders(abs string, files []pack.File) []string {
	var folders []string

	for _, file := range files {
		folder := path.Dir(file.Path)
		if slices.Contains(buildFiles(), path.Base(file.Path)) &&
			!slices.Contains(folders, folder) &&
			core.IsBazel(filepath.Join(abs, filepath.FromSlash(folder))) {
			folders = append(folders, folder)
		}
	}

	return folders
}

// layoutOf sorts the folders the package ships: nested modules are never claimed, and samples
// only when there is no other library.
func layoutOf(abs string) (layout, error) {
	files, err := pack.Sources(abs)
	if err != nil {
		return layout{}, err //nolint:wrapcheck // worded by pack
	}

	var out layout

	out.nested = modulesBelow(files)
	libraries := libraryFolders(abs, files)

	libraries = slices.DeleteFunc(libraries, func(folder string) bool {
		return slices.ContainsFunc(out.nested, func(module string) bool {
			return folder == module || strings.HasPrefix(folder, module+"/")
		})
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

// lone gives the plan of the only library to claim, or nil when there are more.
func lone(abs string) (*core.Plan, string, error) {
	found, err := layoutOf(abs)
	if err != nil || len(found.claimed) != 1 {
		return nil, "", err
	}

	folder := filepath.Join(abs, filepath.FromSlash(found.claimed[0]))

	plan, err := core.Bazel(folder)
	// ErrBad also covers a BUILD file that holds several libraries.
	if errors.Is(err, core.ErrBad) {
		return nil, "", nil
	}

	if err != nil {
		return nil, "", err //nolint:wrapcheck // core wraps its own errors
	}

	return &plan, folder, nil
}

// core refuses the bazel-* links, so it plans a copy of the files the package ships.
func shipped(root string) (core.Bundle, error) {
	found, err := layoutOf(root)
	if err != nil {
		return core.Bundle{}, err
	}

	tree, err := os.MkdirTemp("", "rtly-claims-")
	if err != nil {
		return core.Bundle{}, fmt.Errorf("make work folder: %w", err)
	}

	defer os.RemoveAll(tree) //nolint:errcheck // a leftover temp folder is harmless

	err = pack.CopyTree(root, tree)
	if err != nil {
		return core.Bundle{}, err //nolint:wrapcheck // worded by pack
	}

	err = leaveOut(tree, found)
	if err != nil {
		return core.Bundle{}, fmt.Errorf("make work folder: %w", err)
	}

	bundle, err := core.Package(tree)
	if err != nil {
		return core.Bundle{}, advise(err, root, found.claimed)
	}

	return bundle, nil
}

func leaveOut(tree string, found layout) error {
	for _, folder := range found.nested {
		err := os.RemoveAll(filepath.Join(tree, filepath.FromSlash(folder)))
		if err != nil {
			return fmt.Errorf("leave out %s: %w", folder, err)
		}
	}

	used := referenced(tree, found.claimed)

	for _, folder := range found.samples {
		if used[folder] {
			continue
		}

		for _, name := range buildFiles() {
			err := os.Remove(filepath.Join(tree, filepath.FromSlash(folder), name))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("leave out %s: %w", folder, err)
			}
		}
	}

	return nil
}

var labelPackage = regexp.MustCompile(`"//([^":]*)[":]`)

// referenced names the packages that the folders' BUILD files depend on, directly or not.
func referenced(tree string, folders []string) map[string]bool {
	used, queue := map[string]bool{}, slices.Clone(folders)

	for len(queue) > 0 {
		for _, name := range buildFiles() {
			file := filepath.Join(tree, filepath.FromSlash(queue[0]), name)

			raw, err := os.ReadFile(file) //nolint:gosec // the work folder
			if err != nil {
				continue
			}

			for _, match := range labelPackage.FindAllStringSubmatch(string(raw), -1) {
				if !used[match[1]] && filepath.IsLocal(filepath.FromSlash(match[1])) {
					used[match[1]] = true
					queue = append(queue, match[1])
				}
			}
		}

		queue = queue[1:]
	}

	return used
}

var sharedName = regexp.MustCompile(`hold a rattle_library named "([\w-]+)"`)

func advise(err error, root string, folders []string) error {
	if strings.Contains(err.Error(), "Bazel would obey the file") {
		return fmt.Errorf("%w: remove that file from the package and run again", err)
	}

	match := sharedName.FindStringSubmatch(err.Error())
	if match == nil {
		return err
	}

	named := regexp.MustCompile(`\bname\s*=\s*"` + match[1] + `"`)

	var holders []string

	for _, folder := range folders {
		for _, name := range buildFiles() {
			file := filepath.Join(root, filepath.FromSlash(folder), name)

			raw, readErr := os.ReadFile(file) //nolint:gosec // the project
			if readErr == nil && named.Match(raw) {
				holders = append(holders, folder)
			}
		}
	}

	return fmt.Errorf("%w: they are in %s, give each library its own name",
		err, strings.Join(holders, " and "))
}

func prove(
	ctx context.Context,
	run Runner,
	root, abs string,
	flags []string,
	plans []core.Plan,
) error {
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return fmt.Errorf("%w: %w", core.ErrBad, err)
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
	})

	err = run(ctx, root, slices.Concat([]string{verb}, flags, targets)...)
	if err != nil && len(plans) > 1 {
		return named(err, libraries)
	}

	return err
}

var failedTarget = regexp.MustCompile(
	`ERROR: [^\n]*?(//[\w.+/-]*:[\w-]+)|(//[\w.+/-]*:[\w-]+)\s+FAILED`,
)

func named(err error, libraries map[string]string) error {
	for _, match := range failedTarget.FindAllStringSubmatch(err.Error(), -1) {
		if library, found := libraries[match[1]+match[2]]; found {
			return fmt.Errorf("library %s: %w", library, err)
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

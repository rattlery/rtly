package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/projlock"
	"github.com/rattlery/rtly/internal/say"
)

const (
	cmdBuild  = "build"
	buildArgs = 3
	thisProj  = "this project"
)

const noProgram = "this project has no program (no rattle_binary in a BUILD file).\n" +
	"rtly new <name> --bin starts one.\n" +
	"A library is built and tested with rtly test."

func checkLocalHost(ctx context.Context, dir string) error {
	err := needHost(ctx, "build it "+onLinux(ctx)+". rtly init --ci is for publishing. "+
		"Here you can edit the project and add packages with rtly add")
	if err == nil || hasProgram(bazel.ProjectDir(dir)) {
		return err
	}

	return reworded{error: err, text: noProgram + "\n" + err.Error()}
}

const buildFile = "BUILD.bazel"

func namesProgram(path string) bool {
	//nolint:gosec // a BUILD file of the project
	text, err := os.ReadFile(path)

	return err == nil && strings.Contains(string(text), "rattle_binary(")
}

func hasProgram(root string) bool {
	found := false
	err := fs.WalkDir(os.DirFS(root), ".", func(path string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil //nolint:nilerr // an unreadable folder holds no program to name
		case entry.IsDir() && path != "." &&
			(strings.HasPrefix(entry.Name(), ".") || strings.HasPrefix(entry.Name(), "bazel-")):
			return fs.SkipDir
		case entry.Name() != bareBuild && entry.Name() != buildFile:
			return nil
		}

		if namesProgram(filepath.Join(root, path)) {
			found = true

			return fs.SkipAll
		}

		return nil
	})

	return err == nil && found
}

// folderArg tells a project folder from a package name.
func folderArg(text string) bool {
	if strings.HasPrefix(text, ".") || filepath.IsAbs(text) || strings.HasSuffix(text, "/") {
		return true
	}

	_, err := fetch.ParseSpec(fetch.FromAddress(text))
	if err == nil || installedName(text) != text {
		return false
	}

	info, err := os.Stat(text)

	return err == nil && info.IsDir()
}

func buildCmd(ctx context.Context, deps env, args []string) error {
	rest, bin, err := takeFlag(args, flagBin)
	if err != nil {
		return err
	}

	dir := "."

	switch {
	case len(rest) == 0:
	case len(rest) == 1 && !strings.HasPrefix(rest[0], "-"):
		dir = rest[0]
	default:
		return usageError("build takes a project folder. " + usageOf(cmdBuild))
	}

	return inProject(ctx, deps, cmdBuild, dir, func(project localProject) error {
		near := project.near(deps, strings.Join(rest, ""), bin)

		chosen := near.programs
		if bin == "" {
			chosen = without(chosen, func(program claims.Binary) bool { return program.Sample })
		} else {
			chosen, err = chooseBinaries(chosen, near.whose, bin, installedPackage{Programs: nil})
			if err != nil {
				return err
			}
		}

		flags, err := project.build(ctx, deps, chosen)
		if err != nil {
			return err
		}

		project.sayBuilt(ctx, deps, flags, chosen)

		return nil
	})
}

// dashesHint adds to err that a bare word in a project may have been meant for its program.
func dashesHint(word string, err error) error {
	here, lost := os.Getwd()
	if err == nil || lost != nil || !lock.NameRE.MatchString(word) {
		return err
	}

	_, lost = core.Workspace(here)
	if lost != nil {
		return err
	}

	return fmt.Errorf("%w. To pass it to your program: rtly run -- %s", err, word)
}

// runLocal builds the project in dir and hands over to its program.
func runLocal(ctx context.Context, deps env, dir string, opts runOpts) error {
	// Taken before rtly adds the toolchain to PATH.
	environ := os.Environ()

	// Standard output is the program's alone.
	deps.stdout = deps.errlog.Writer()
	if isQuiet(ctx) {
		deps.stdout = warnings{out: deps.stdout}
	}

	var (
		program string
		name    string
	)

	err := inProject(ctx, deps, cmdRun, dir, func(project localProject) error {
		near := project.near(deps, opts.pkg, opts.bin)

		chosen, err := chooseBinaries(
			near.programs,
			near.whose,
			opts.bin,
			installedPackage{Programs: nil},
		)
		if err != nil {
			return err
		}

		name = chosen[0].Name

		flags, err := project.build(ctx, deps, chosen[:1])
		if err != nil {
			return err
		}

		program, err = project.made(ctx, flags, chosen[0])

		return err
	})
	if err != nil {
		return err
	}

	sayRated(ctx, deps)

	return start(ctx, program, name, opts.args, environ)
}

type localProject struct {
	run      builder
	root     string
	folder   string
	flags    []string
	programs []claims.Binary
}

// folderWithin names dir as Bazel names a package of the project at root.
func folderWithin(root, dir string) string {
	folder, err := filepath.Rel(root, dir)
	if err != nil || folder == "." {
		return ""
	}

	return filepath.ToSlash(folder)
}

type nearby struct {
	whose    string
	programs []claims.Binary
}

// near gives the programs of the folder that was meant, and the name to call them by. A folder
// with none of its own has its package's, and else the project's.
func (p *localProject) near(deps env, typed, bin string) nearby {
	folder, mine := p.nearest()
	whose := cmp.Or(folder, thisProj)

	if typed != "" && p.folder != "" && len(programsIn(p.programs, p.folder)) == 0 {
		warn(deps, []string{typed + " has no program of its own, so this takes the programs of " +
			cmp.Or(folder, "the whole project")})
	}

	wanted := func(program claims.Binary) bool {
		return bin == programName(mine, program) || bin == program.Dir+"/"+program.Name
	}
	if bin != "" && !slices.ContainsFunc(mine, wanted) {
		return nearby{programs: p.programs, whose: thisProj}
	}

	return nearby{programs: mine, whose: whose}
}

// nearest gives the first folder with programs for p's folder, up to its package, else the project.
func (p *localProject) nearest() (string, []claims.Binary) {
	for folder := p.folder; ; folder = parentFolder(folder) {
		mine := programsIn(p.programs, folder)
		if len(mine) > 0 {
			return folder, mine
		}

		if folder == "" || holdsBuild(p.root, folder) {
			return "", p.programs
		}
	}
}

// programsIn gives the programs in folder and under it, where "" is the project root.
func programsIn(programs []claims.Binary, folder string) []claims.Binary {
	return slices.DeleteFunc(slices.Clone(programs), func(program claims.Binary) bool {
		return folder != "" && program.Dir != folder && !strings.HasPrefix(program.Dir, folder+"/")
	})
}

func parentFolder(folder string) string {
	return folder[:max(strings.LastIndex(folder, "/"), 0)]
}

func holdsBuild(root, folder string) bool {
	return slices.ContainsFunc([]string{"BUILD", "BUILD.bazel"}, func(name string) bool {
		_, err := os.Stat(filepath.Join(root, filepath.FromSlash(folder), name))

		return err == nil
	})
}

func (p *localProject) sayBuilt(
	ctx context.Context, deps env, flags []string, programs []claims.Binary,
) {
	for _, program := range programs {
		file, err := p.made(ctx, flags, program)
		if err != nil {
			deps.errlog.Printf("Warning: the build passed, but %v", err)
		} else {
			say.Printf(deps.stdout, "Built %s\n", file)
		}
	}
}

// build gives back the flags it built with.
func (p *localProject) build(
	ctx context.Context, deps env, programs []claims.Binary,
) ([]string, error) {
	cache, std := buildCache(p.root)
	flags := p.flags

	refused := cache.dir != "" && !usableCache(deps, cache.dir)
	if refused {
		cache = proofCache{dir: "", stamp: ""}
		flags = slices.Concat(flags, []string{"--disk_cache="})
	}

	// Bazel makes this link with the first build.
	_, err := os.Lstat(filepath.Join(p.root, "bazel-bin"))
	if refused || err != nil && !std && !cache.kept() {
		sayLongBuild(deps.stdout)
		sayOfferStd(deps.stdout, p.root)
	}

	labels := make([]string, 0, len(programs))
	for _, program := range programs {
		labels = append(labels, program.Label())
	}

	err = p.run.build(ctx, p.root, slices.Concat([]string{"build"}, flags, labels)...)
	if err == nil {
		cache.built()
	}

	return flags, err
}

// made asks Bazel for the file the build made, since bazel-bin may be anything.
func (p *localProject) made(
	ctx context.Context, flags []string, program claims.Binary,
) (string, error) {
	// The files cquery prints are relative to this folder.
	base, err := p.run.query(ctx, p.root,
		slices.Concat([]string{"info"}, flags, []string{"execution_root"})...)
	if err != nil {
		return "", err
	}

	out, err := p.run.query(ctx, p.root, slices.Concat(
		[]string{"cquery", "--noshow_progress", "--output=files"}, flags, []string{program.Label()},
	)...)
	if err != nil {
		return "", err
	}

	for line := range strings.Lines(string(out)) {
		name := strings.TrimSpace(line)
		if filepath.Base(name) != program.Name {
			continue
		}

		file := filepath.Join(strings.TrimSpace(string(base)), filepath.FromSlash(name))

		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}

		linked := filepath.Join(p.root, filepath.FromSlash(program.Path()))

		short, err := os.Stat(linked)
		if err == nil && os.SameFile(info, short) {
			return linked, nil
		}

		return file, nil
	}

	return "", fetch.Fail( //nolint:wrapcheck // ours
		fetch.ErrRefused,
		"Bazel left no file for "+program.Label()+", so there is no program to start",
	)
}

// inProject readies the project around dir as a build needs it, and calls then from its root.
func inProject(
	ctx context.Context, deps env, command, dir string, then func(localProject) error,
) error {
	abs, err := folderAt(command, dir)
	if err != nil {
		return err
	}

	root, err := core.Workspace(abs)
	if err != nil {
		return usageError(noProjectHere(deps, dir))
	}

	err = checkLocalHost(ctx, abs)
	if err != nil {
		return err
	}

	err = checkBuildTools(ctx)
	if err != nil {
		return err
	}

	var project localProject

	err = atRoot(ctx, deps, command, root, func() error {
		var failed error

		project, failed = readyProject(ctx, deps, root)

		return failed
	})
	if err != nil {
		return err
	}

	project.folder = folderWithin(root, abs)

	return then(project)
}

// atRoot calls ready from the project root while no other rtly works in that folder.
func atRoot(ctx context.Context, deps env, command, root string, ready func() error) error {
	was, err := os.Getwd()
	if err != nil {
		return refuse(err.Error())
	}

	err = os.Chdir(root)
	if err != nil {
		return refuse(err.Error())
	}

	defer func() { _ = os.Chdir(was) }() //nolint:errcheck // it was the current folder

	release, err := projlock.Take(
		ctx,
		filepath.Join(root, filepath.FromSlash(projectLockPath)),
		"rtly "+command,
		func(holder string) {
			say.Printf(deps.errlog.Writer(), "waiting for %s in this folder\n", holder)
		},
	)
	if err != nil {
		return err //nolint:wrapcheck // worded by projlock
	}

	defer release()

	return ready()
}

// Workspace walks up, so a folder that is not there would find the project around it.
func folderAt(command, dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", usageError(err.Error())
	}

	info, err := os.Stat(abs)
	if err == nil && info.IsDir() {
		return abs, nil
	}

	text := "no folder " + dir
	if (command == cmdTest || command == cmdCheck) && targetLike(dir) {
		text += ". A Bazel target goes after --: rtly " + command + " -- " + dir
	}

	if command == cmdBuild {
		text += ". To build one program, use rtly build --bin <name>"
	}

	return "", usageError(text)
}

func targetLike(word string) bool {
	return strings.HasPrefix(word, "//") ||
		strings.Contains(word, ":") && filepath.VolumeName(word) == ""
}

func noProjectHere(deps env, dir string) string {
	text := "no project in " + dir + " (no MODULE.bazel): rtly new <name> --bin starts a program"
	if deps.canPublish {
		text += ", and rtly run github.com/owner/name runs one from a package"
	}

	return text
}

// readyFlags restores, links and fetches what Bazel needs in root, and gives the flags to build with.
func readyFlags(ctx context.Context, deps env, root string) ([]string, error) {
	err := restoreMissing(ctx, deps)
	if err != nil {
		return nil, err
	}

	needed := func() bool { return claims.Unlinked(root) || claims.NeedsOverride(root) }
	tell := func(line string) { say.Printf(deps.stdout, "%s\n", line) }

	err = fetchToolchain(ctx, deps, root, needed, 0, tell)
	if err != nil {
		return nil, err
	}

	if claims.Unlinked(root) {
		linkNew(deps, root)
	}

	flags, err := claims.ProjectFlags(root)
	if err != nil {
		return nil, err //nolint:wrapcheck // worded by claims
	}

	return flags, nil
}

func readyProject(ctx context.Context, deps env, root string) (localProject, error) {
	none := localProject{
		root: "", folder: "", flags: nil, programs: nil,
		run: builder{build: nil, query: nil},
	}

	flags, err := readyFlags(ctx, deps, root)
	if err != nil {
		return none, err
	}

	shareBazelCache(deps, ".", bazel.AddImport)

	run, faked := ctx.Value(builderKey{}).(builder)
	if !faked {
		run = ownBazel(quietArgs(ctx))
	}

	programs, err := claims.QueryBinaries(ctx, run.query, root, flags)
	if err != nil {
		return none, err //nolint:wrapcheck // worded by the runner
	}

	programs = ownPrograms(programs)

	if len(programs) == 0 {
		return none, fetch.Fail(fetch.ErrRefused, noProgram) //nolint:wrapcheck // ours
	}

	return localProject{root: root, folder: "", flags: flags, programs: programs, run: run}, nil
}

func ownPrograms(programs []claims.Binary) []claims.Binary {
	// The programs rattle_test builds for itself are not the project's own.
	programs = slices.DeleteFunc(programs, func(program claims.Binary) bool {
		return program.Harness && strings.HasSuffix(program.Name, "_harness")
	})
	// A program with a test is still one to run beside the others.
	for i := range programs {
		programs[i].Harness = false
	}

	return programs
}

// restoreMissing restores what rtly.lock lists and a fresh clone lacks.
func restoreMissing(ctx context.Context, deps env) error {
	file, err := lock.Read(".")
	if err != nil {
		return nil //nolint:nilerr // Bazel says what is missing
	}

	for _, row := range file.Packages {
		_, err = os.Stat(unpacked(".", row.Name, row.Version))
		if err != nil {
			return fetchCmd(ctx, deps, nil)
		}
	}

	return nil
}

func quietArgs(ctx context.Context) []string {
	if isQuiet(ctx) {
		return []string{"--ui_event_filters=-info", "--noshow_progress"}
	}

	return nil
}

// ownBazel runs Bazel as the user would, with their settings and caches.
func ownBazel(quiet []string) builder {
	command := func(ctx context.Context, root string, args []string) (*exec.Cmd, error) {
		path, err := exec.LookPath("bazel")
		if err != nil {
			return nil, claims.ErrNoBazel
		}

		if agent.Offline() {
			args = slices.Insert(slices.Clone(args), 1, "--nofetch")
		}

		cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // path from LookPath

		cmd.Dir, cmd.Stderr, cmd.Env = root, os.Stderr, append(os.Environ(), noWrapper)

		return cmd, nil
	}

	return builder{
		build: func(ctx context.Context, root string, args ...string) error {
			args = slices.Insert(slices.Clone(args), 1, quiet...)

			cmd, err := command(ctx, root, args)
			if err != nil {
				return err
			}

			cmd.Stdout = io.Writer(os.Stderr)

			return failed(cmd.Run(), "the build failed: see Bazel's output above")
		},
		query: func(ctx context.Context, root string, args ...string) ([]byte, error) {
			// Bazel puts an Invocation ID line before every answer.
			cmd, err := command(
				ctx,
				root,
				slices.Insert(slices.Clone(args), 1, "--ui_event_filters=-info"),
			)
			if err != nil {
				return nil, err
			}

			out, err := cmd.Output()

			return out, failed(err, "bazel could not read the project: see its output above")
		},
	}
}

func failed(err error, why string) error {
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		return fetch.Fail(fetch.ErrRefused, why+offlineBazel()) //nolint:wrapcheck // ours
	}

	return err
}

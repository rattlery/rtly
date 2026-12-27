package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

const (
	cmdRun     = "run"
	dashes     = "--"
	runMaxArgs = math.MaxInt
)

var errNotBuilt = errors.New("not built yet")

type launchKey struct{}

type runOpts struct {
	pkg, bin string
	args     []string
}

// ownArgs gives the arguments before "--", which are the ones rtly reads.
func ownArgs(args []string) []string {
	if end := slices.Index(args, dashes); end >= 0 {
		return args[:end]
	}

	return args
}

func runCmd(ctx context.Context, deps env, args []string) error {
	opts, err := parseRun(args)
	if err != nil {
		return err
	}

	if opts.pkg == "" || folderArg(opts.pkg) {
		return runLocal(ctx, deps, cmp.Or(opts.pkg, "."), opts)
	}

	opts.pkg, err = runSpec(ctx, deps, opts.pkg, args)
	if err != nil {
		return err
	}

	// Taken before rtly adds the toolchain to PATH.
	environ := os.Environ()

	// Standard output is the program's alone.
	deps.stdout = deps.errlog.Writer()
	if isQuiet(ctx) {
		deps.stdout = warnings{out: deps.stdout}
	}

	program, err := runnable(ctx, deps, opts)
	err = dashesHint(opts.pkg, err)

	if agent.Offline() && (errors.Is(err, fetch.ErrNetwork) || errors.Is(err, errNotBuilt)) {
		return fetch.Fail( //nolint:wrapcheck // worded here
			fetch.ErrNetwork,
			opts.pkg+" is not built and checked on this machine yet, so run needs the network: "+
				"run it without --offline and "+agent.OfflineEnv,
		)
	}

	if err != nil {
		return err
	}

	// Nothing runs after the program takes over, so this is said first.
	sayRated(ctx, deps)
	sayNotAsked(cmdInstall, deps.errlog.Writer())

	return start(ctx, program, filepath.Base(program), opts.args, environ)
}

// runSpec leaves a machine that cannot run to the refusal that says so.
func runSpec(ctx context.Context, deps env, typedSpec string, args []string) (string, error) {
	spec, err := lockedSpec(typedSpec)
	if err != nil {
		return "", err
	}

	base, _, _ := strings.Cut(spec, "@")
	if lock.NameRE.MatchString(base) && checkHost(ctx, cmdRun) == nil {
		typed := append([]string{cmdRun}, args...)

		return spec, dashesHint(spec, bareName(ctx, deps, typed, nameArgs(typed)[0]))
	}

	return spec, nil
}

func start(ctx context.Context, program, name string, args, environ []string) error {
	launch, faked := ctx.Value(launchKey{}).(func(string, []string, []string) error)
	if !faked {
		// Replacing rtly passes on the streams, signals and exit code as they are.
		launch = syscall.Exec
	}

	err := launch(program, append([]string{name}, args...), environ)
	if err != nil {
		return fmt.Errorf("start %s: %w", program, err)
	}

	return nil
}

func parseRun(args []string) (runOpts, error) {
	var opts runOpts

	own := ownArgs(args)
	if len(own) < len(args) {
		opts.args = args[len(own)+1:]
	}

	rest, bin, err := takeFlag(own, flagBin)
	if err != nil {
		return opts, err
	}

	if len(rest) > 1 || len(rest) == 1 && strings.HasPrefix(rest[0], "-") {
		return opts, usageError(
			"run takes one package or project folder, and the program's arguments after --. " +
				usageOf(cmdRun),
		)
	}

	opts.bin = bin
	if len(rest) == 1 {
		opts.pkg = rest[0]
	}

	return opts, nil
}

// lockedSpec writes out the short name of a package in rtly.lock, as add and why take it.
func lockedSpec(text string) (string, error) {
	base, version, hasAt := strings.Cut(text, "@")

	full := installedName(base)
	if full == base {
		file, err := lock.Read(".")
		several := err == nil && slices.ContainsFunc(file.Packages, func(row lock.Package) bool {
			_, name := lock.SplitName(row.Name)

			return name == base
		})

		if several {
			return "", lockedName(file, base)
		}

		return text, nil
	}

	if hasAt {
		full += "@" + version
	}

	return full, nil
}

// runnable gives the built program, after the same fetch and checks as rtly install.
func runnable(ctx context.Context, deps env, opts runOpts) (string, error) {
	err := checkHost(ctx, cmdRun)
	if err != nil {
		return "", err
	}

	client, err := newFetch(deps)
	if err != nil {
		return "", err
	}

	text, err := installSpec(ctx, deps, client, opts.pkg)
	if err != nil {
		return "", err
	}

	work, err := newBuildFolder(text)
	if err != nil {
		return "", err
	}

	defer removeAll(work)

	all, root, err := fetchProgram(ctx, deps, client, work, text)
	if err != nil {
		return "", err
	}

	got := &all[0]

	folder, err := runFolder(work, got.Name, opts.bin)
	if err != nil {
		return "", err
	}

	if built := keptProgram(folder); built != "" {
		return built, nil
	}

	if agent.Offline() {
		if opts.bin == "" {
			return builtWithBin(work, got.Name)
		}

		return "", errNotBuilt
	}

	return buildRun(ctx, deps, all, work, root, folder, opts.bin)
}

func buildRun(
	ctx context.Context, deps env, fetched []fetch.Result, work, root, folder, bin string,
) (string, error) {
	got := &fetched[0]

	err := checkBuildTools(ctx)
	if err != nil {
		return "", err
	}

	// The toolchain is looked up from the work folder, so nothing is written in a project.
	run, all, err := loadPrograms(ctx, deps, work, work, root, fetched, "Building", "")
	if err != nil {
		return "", err
	}

	programs, err := chooseBinaries(all, got.Name, bin, installedPackage{Programs: nil})
	if err != nil {
		return "", err
	}

	err = safeNames(got.Name, programs)
	if err != nil {
		return "", err
	}

	err = buildBinaries(ctx, deps, run.build, root, programs)
	if err != nil {
		return "", err
	}

	target := filepath.Join(folder, programs[0].Name)

	err = copyProgram(filepath.Join(root, filepath.FromSlash(programs[0].Path())), target)
	if err != nil {
		return "", err
	}

	say.Printf(deps.stdout, "Running %s from %s %s.\n", programs[0].Name, got.Name, got.Version)

	return target, nil
}

// builtWithBin gives the one program that earlier runs built with --bin from the same packages.
func builtWithBin(work, pkg string) (string, error) {
	folder, err := runFolder(work, pkg, "")
	if err != nil {
		return "", err
	}

	parent := filepath.Dir(folder)
	entries, _ := os.ReadDir(parent) //nolint:errcheck // absent before the first run
	found := map[string]string{}

	for _, entry := range entries {
		built := keptProgram(filepath.Join(parent, entry.Name()))
		if built == "" {
			continue
		}

		name := filepath.Base(built)

		same, err := runFolder(work, pkg, name)
		if err != nil {
			return "", err
		}

		if filepath.Base(same) == entry.Name() {
			found[name] = built
		}
	}

	names := slices.Sorted(maps.Keys(found))

	switch len(names) {
	case 0:
		return "", errNotBuilt
	case 1:
		return found[names[0]], nil
	default:
		return "", usageError(pkg + " has several programs built here: " +
			strings.Join(names, ", ") + ". Pick one with --bin <name>")
	}
}

// runFolder is new whenever the package, one of its dependencies or --bin differs.
func runFolder(work, pkg, bin string) (string, error) {
	file, err := lock.Read(work)
	if err != nil {
		return "", fmt.Errorf("lock: %w", err)
	}

	rows := []string{bin}
	for _, row := range file.Packages {
		rows = append(rows, row.Name+"@"+row.Version)
	}

	slices.Sort(rows[1:])

	built, err := builtFolder()
	if err != nil {
		return "", err
	}

	sum := sha256.Sum256([]byte(strings.Join(rows, "\n")))
	parent := filepath.Join(built, bazel.ModuleName(pkg))

	return filepath.Join(parent, hex.EncodeToString(sum[:])), nil
}

func builtFolder() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("find the cache folder: %w", err)
	}

	return filepath.Join(cache, "rtly", cmdRun), nil
}

type runBuilds struct {
	folder string
	files  int
	size   int64
}

func builtPrograms(use fetch.CacheAction) (runBuilds, error) {
	var out runBuilds

	folder, err := builtFolder()
	if err != nil {
		return out, err
	}

	out.folder = folder

	err = filepath.WalkDir(folder, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}

		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("size of %s: %w", entry.Name(), err)
		}

		out.files++
		out.size += info.Size()

		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}

	if err == nil && use == fetch.CacheRemove {
		err = os.RemoveAll(folder)
	}

	if err != nil {
		return out, fetch.Fail( //nolint:wrapcheck // Fail words the refusal for the user
			fetch.ErrRefused, "read or clean "+folder+": "+err.Error())
	}

	return out, nil
}

// keptProgram gives the program an earlier run left in folder, or nothing.
func keptProgram(folder string) string {
	entries, _ := os.ReadDir(folder) //nolint:errcheck // absent before the first run

	for _, entry := range entries {
		// copyProgram writes under a dot name until the program is whole.
		if !strings.HasPrefix(entry.Name(), ".") {
			return filepath.Join(folder, entry.Name())
		}
	}

	return ""
}

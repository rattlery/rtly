package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	installEnv   = "RTLY_INSTALL"
	installsFile = "installed.json"
	programPerm  = 0o755
	folderPerm   = 0o750
	statePerm    = 0o644
)

var errInstallHost = errors.New("programs are built on x86-64 Linux only")

type installedProgram struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type installedPackage struct {
	Version  string             `json:"version"`
	Programs []installedProgram `json:"programs"`
}

type installs map[string]installedPackage

type installOpts struct {
	pkg, bin, to string
	force, list  bool
}

type builderKey struct{}

type builder struct {
	build claims.Runner
	query claims.Querier
}

func installCmd(ctx context.Context, deps env, args []string) error {
	opts, err := parseInstall(args)
	if err != nil {
		return err
	}

	if opts.list {
		return listInstalls(deps)
	}

	host := thisMachine(ctx)

	err = toolchain.CheckPlatform(host.goos, host.goarch, host.cpuinfo)
	if err != nil {
		return fmt.Errorf("%w (%w): run rtly install on an x86-64 Linux machine with AVX2, "+
			"such as a VM or a CI job, and copy the program from there", errInstallHost, err)
	}

	return installPackage(ctx, deps, opts)
}

func parseInstall(args []string) (installOpts, error) {
	var opts installOpts

	rest, folder, err := takeFlag(args, flagTo)
	if err != nil {
		return opts, err
	}

	rest, opts.bin, err = takeFlag(rest, flagBin)
	if err != nil {
		return opts, err
	}

	opts.to = folder
	opts.force = slices.Contains(rest, flagForce)
	opts.list = slices.Contains(rest, flagList)
	rest = slices.DeleteFunc(
		rest,
		func(arg string) bool { return arg == flagForce || arg == flagList },
	)

	switch {
	case opts.list && len(rest) == 0:
	case !opts.list && len(rest) == 1 && !strings.HasPrefix(rest[0], "-"):
		opts.pkg = rest[0]
	default:
		return opts, usageError("install takes one package, or --list. " + usageOf(cmdInstall) +
			". To get what your project needs, rtly fetch installs what rtly.lock lists")
	}

	return opts, nil
}

func usageOf(name string) string {
	entry, _ := docFor(name)

	return "Usage: " + entry.usageLine()
}

func installPackage(ctx context.Context, deps env, opts installOpts) error {
	state, err := readInstalls()
	if err != nil {
		return err
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	text, err := installSpec(ctx, deps, client, opts.pkg)
	if err != nil {
		return err
	}

	got, root, err := fetchProgram(ctx, deps, client, text)
	if err != nil {
		return err
	}

	bazelRun, err := prepareBuild(ctx, deps, root)
	if err != nil {
		return err
	}

	all, err := listBinaries(ctx, bazelRun.query, root)
	if err != nil {
		return err
	}

	programs, err := chooseBinaries(all, got.Name, opts.bin, state[got.Name])
	if err != nil {
		return err
	}

	targets, err := installTargets(deps, state, got.Name, programs, opts)
	if err != nil {
		return err
	}

	err = buildBinaries(ctx, deps, bazelRun.build, root, programs)
	if err != nil {
		return err
	}

	return placeBinaries(deps, state, &got, root, programs, targets)
}

// installSpec reads the same name, version and range forms as rtly add.
func installSpec(
	ctx context.Context,
	deps env,
	client *fetch.Client,
	asked string,
) (string, error) {
	text := readShorthand(deps.stdout, []string{asked})[0]

	want, err := parseRequest(text)
	if err != nil || want.rng == "" {
		return text, err
	}

	owner, name := lock.SplitName(want.name)

	version, err := client.ResolveRange(
		ctx,
		fetch.Spec{Owner: owner, Name: name, Version: ""},
		want.rng,
	)
	if err != nil {
		return "", err //nolint:wrapcheck // worded by fetch
	}

	return want.name + "@" + version, nil
}

// fetchProgram unpacks the package and its dependencies, checked as rtly add checks them.
func fetchProgram(
	ctx context.Context, deps env, client *fetch.Client, text string,
) (fetch.Result, string, error) {
	var none fetch.Result

	spec, err := fetch.ParseSpec(text)
	if err != nil {
		return none, "", err //nolint:wrapcheck // worded by fetch
	}

	work, err := installWork(spec.Full())
	if err != nil {
		return none, "", err
	}

	removeAll(work)

	err = os.MkdirAll(work, folderPerm)
	if err != nil {
		return none, "", fmt.Errorf("make work folder: %w", err)
	}

	all, err := client.AddTree(ctx, work, text, true)
	if err != nil {
		return none, "", err //nolint:wrapcheck // worded by fetch
	}

	reportPackages(ctx, deps, client, all, "Fetched")

	owner, name := lock.SplitName(all[0].Name)

	return all[0], filepath.Join(work, ".rtly", "pkgs", owner, name, all[0].Version), nil
}

// installWork is the same folder every time, so Bazel reuses what it built there.
func installWork(pkg string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("find the cache folder: %w", err)
	}

	return filepath.Join(cache, "rtly", "install", bazel.ModuleName(pkg)), nil
}

// chooseBinaries takes --bin, or else what is installed already, or else the only program.
// Programs in test, example and benchmark folders count only when there is no other, or with --bin.
func chooseBinaries(
	all []claims.Binary,
	pkg, bin string,
	had installedPackage,
) ([]claims.Binary, error) {
	if len(all) == 0 {
		why := pkg + " holds no program (no rattle_binary): to use it as a library, run rtly add " + pkg

		return nil, fetch.Fail(fetch.ErrRefused, why) //nolint:wrapcheck // ours
	}

	shipped := slices.DeleteFunc(
		slices.Clone(all),
		func(program claims.Binary) bool { return program.Sample },
	)
	if len(shipped) == 0 {
		shipped = all
	}

	chosen := slices.DeleteFunc(slices.Clone(all), func(program claims.Binary) bool {
		if bin != "" {
			return bin != programName(all, program) && bin != program.Dir+"/"+program.Name
		}

		return !slices.ContainsFunc(had.Programs, func(old installedProgram) bool {
			return old.Name == program.Name
		})
	})

	switch {
	case bin != "" && len(chosen) != 1:
		return nil, usageError(
			pkg + " has no single program " + bin + ". It has: " + programNames(all),
		)
	case len(chosen) > 0:
		return chosen, nil
	case len(shipped) == 1:
		return shipped, nil
	default:
		return nil, usageError(pkg + " has several programs: " + programNames(shipped) +
			". Pick one with --bin <name>")
	}
}

func programNames(all []claims.Binary) string {
	names := make([]string, 0, len(all))
	for _, program := range all {
		names = append(names, programName(all, program))
	}

	return strings.Join(names, ", ")
}

func programName(all []claims.Binary, program claims.Binary) string {
	same := 0

	for _, other := range all {
		if other.Name == program.Name {
			same++
		}
	}

	if same > 1 {
		return program.Dir + "/" + program.Name
	}

	return program.Name
}

func binDir(folder string) (string, error) {
	if folder == "" {
		folder = os.Getenv(installEnv)
	}

	if folder == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find your home folder: %w", err)
		}

		folder = filepath.Join(home, ".local", "bin")
	}

	dir, err := filepath.Abs(folder)
	if err != nil {
		return "", usageError(err.Error())
	}

	return dir, nil
}

// installTargets says where each program goes, and stops before the build at a file that is not ours.
func installTargets(
	deps env, state installs, pkg string, programs []claims.Binary, opts installOpts,
) ([]string, error) {
	dir, err := binDir(opts.to)
	if err != nil {
		return nil, err
	}

	targets := make([]string, 0, len(programs))

	for _, program := range programs {
		target := filepath.Join(dir, program.Name)

		for _, old := range state[pkg].Programs {
			if opts.to == "" && old.Name == program.Name {
				target = old.Path
			}
		}

		why := inTheWay(state, pkg, target)

		switch {
		case why == "":
		case !opts.force:
			return nil, fetch.Fail(fetch.ErrRefused, target+" "+why+ //nolint:wrapcheck // ours
				", so it was left alone: pass --force to replace it, or --to another folder")
		default:
			say.Printf(deps.stdout, "Warning: replacing %s, which %s.\n", target, why)
		}

		targets = append(targets, target)
	}

	return targets, nil
}

// inTheWay says why the file at target is not one this package put there, or nothing.
func inTheWay(state installs, pkg, target string) string {
	_, err := os.Lstat(target)
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}

	for owner, entry := range state {
		for _, program := range entry.Programs {
			switch {
			case program.Path != target:
			case owner != pkg:
				return "belongs to " + owner
			case program.SHA256 != digestOf(target):
				return "changed since rtly put it there"
			default:
				return ""
			}
		}
	}

	return "was not put there by rtly"
}

func digestOf(path string) string {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}

	raw, err := os.ReadFile(path) //nolint:gosec // a program rtly installed
	if err != nil {
		return ""
	}

	sum := sha256.Sum256(raw)

	return hex.EncodeToString(sum[:])
}

// prepareBuild gets the toolchain and Bazel ready for the package in root.
func prepareBuild(ctx context.Context, deps env, root string) (builder, error) {
	var run builder

	err := bazel.WriteRC(root, []byte(strings.Join(bazel.RegistryLines(), "\n")+"\n"))
	if err != nil {
		return run, err //nolint:wrapcheck // worded by bazel
	}

	always := func() bool { return true }
	tell := func(line string) { say.Printf(deps.stdout, "%s\n", line) }

	err = fetchToolchain(ctx, deps, ".", always, 0, tell)
	if err != nil {
		return run, err
	}

	run, ok := ctx.Value(builderKey{}).(builder)
	if !ok {
		run = builder{build: streamBazel, query: queryBazel}
	}

	return run, nil
}

func listBinaries(ctx context.Context, query claims.Querier, root string) ([]claims.Binary, error) {
	err := claims.EnsureModule(root)
	if err != nil {
		return nil, err //nolint:wrapcheck // worded by claims
	}

	all, err := claims.Binaries(ctx, query, root)
	if err != nil {
		return nil, err //nolint:wrapcheck // worded by claims and the runner
	}

	return all, nil
}

func buildBinaries(
	ctx context.Context, deps env, run claims.Runner, root string, programs []claims.Binary,
) error {
	for _, program := range programs {
		say.Printf(deps.stdout, "Building %s.\n", program.Name)

		err := claims.BuildBinary(ctx, run, root, program)
		if err != nil {
			return err //nolint:wrapcheck // worded by claims and the runner
		}
	}

	return nil
}

func bazelCommand(ctx context.Context, root string, args []string) (*exec.Cmd, error) {
	path, err := exec.LookPath("bazel")
	if err != nil {
		return nil, fmt.Errorf(
			"%w: bazel. To fix it, %s",
			claims.ErrNoPrograms,
			claims.BazelInstall,
		)
	}

	// Bazel's server would otherwise idle for hours after each install.
	args = append([]string{"--max_idle_secs=15"}, claims.Args(root, args)...)

	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // path from LookPath
	cmd.Dir, cmd.Stderr = root, os.Stderr

	return cmd, nil
}

func queryBazel(ctx context.Context, root string, args ...string) ([]byte, error) {
	cmd, err := bazelCommand(ctx, root, args)
	if err != nil {
		return nil, err
	}

	out, err := cmd.Output()
	if err != nil {
		return out, fetch.Fail(fetch.ErrRefused, //nolint:wrapcheck // ours
			"bazel could not list the programs, so nothing was installed: see its output above")
	}

	return out, nil
}

// streamBazel shows the build as it runs, since it can take long.
func streamBazel(ctx context.Context, root string, args ...string) error {
	cmd, err := bazelCommand(ctx, root, args)
	if err != nil {
		return err
	}

	if note := claims.ToolchainNote(exec.LookPath); note != "" {
		say.Printf(os.Stderr, "%s\n", note)
	}

	cmd.Stdout = os.Stderr

	err = cmd.Run()
	if err != nil {
		return fetch.Fail(fetch.ErrRefused, //nolint:wrapcheck // ours
			"the build failed, so nothing was installed: see Bazel's output above")
	}

	return nil
}

func placeBinaries(
	deps env, state installs, got *fetch.Result, root string,
	programs []claims.Binary, targets []string,
) error {
	for idx, program := range programs {
		target := targets[idx]

		err := copyProgram(filepath.Join(root, filepath.FromSlash(program.Path())), target)
		if err != nil {
			return err
		}

		record(
			state,
			got,
			installedProgram{Name: program.Name, Path: target, SHA256: digestOf(target)},
		)

		err = writeInstalls(state)
		if err != nil {
			return err
		}

		say.Printf(
			deps.stdout,
			"Installed %s from %s %s to %s\n",
			program.Name,
			got.Name,
			got.Version,
			target,
		)
		warnOffPath(deps, filepath.Dir(target))
	}

	return nil
}

// record gives the file to this package alone.
func record(state installs, got *fetch.Result, program installedProgram) {
	for owner, entry := range state {
		entry.Programs = slices.DeleteFunc(entry.Programs, func(old installedProgram) bool {
			return old.Path == program.Path
		})
		state[owner] = entry
	}

	entry := state[got.Name]
	entry.Version = got.Version
	entry.Programs = append(entry.Programs, program)
	state[got.Name] = entry
}

// copyProgram renames into place, so a program that is running can be replaced.
func copyProgram(from, target string) error {
	source, err := os.Open(from) //nolint:gosec // what Bazel built
	if err != nil {
		return fmt.Errorf("the build left no program: %w", err)
	}

	defer func() { _ = source.Close() }() //nolint:errcheck // only read

	err = os.MkdirAll(filepath.Dir(target), folderPerm)
	if err != nil {
		return fmt.Errorf("make %s: %w", filepath.Dir(target), err)
	}

	temp, err := os.CreateTemp(filepath.Dir(target), ".rtly-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", target, err)
	}

	defer func() { _ = os.Remove(temp.Name()) }() //nolint:errcheck // gone once renamed

	_, err = io.Copy(temp, source)

	err = errors.Join(err, temp.Chmod(programPerm), temp.Close())
	if err == nil {
		err = os.Rename(temp.Name(), target)
	}

	if err != nil {
		return fmt.Errorf("write %s: %w", target, err)
	}

	return nil
}

func warnOffPath(deps env, dir string) {
	if !slices.Contains(filepath.SplitList(os.Getenv("PATH")), dir) {
		say.Printf(deps.stdout, "Warning: %s is not on your PATH.\n", dir)
	}
}

func installsPath() (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find the config folder: %w", err)
	}

	return filepath.Join(config, "rtly", installsFile), nil
}

func readInstalls() (installs, error) {
	path, err := installsPath()
	if err != nil {
		return nil, err
	}

	state := installs{}

	raw, err := os.ReadFile(path) //nolint:gosec // our own file
	if errors.Is(err, fs.ErrNotExist) {
		return state, nil
	}

	if err == nil {
		err = json.Unmarshal(raw, &state)
	}

	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	return state, nil
}

func writeInstalls(state installs) error {
	path, err := installsPath()
	if err != nil {
		return err
	}

	maps.DeleteFunc(
		state,
		func(_ string, entry installedPackage) bool { return len(entry.Programs) == 0 },
	)

	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	err = os.MkdirAll(filepath.Dir(path), folderPerm)
	if err == nil {
		err = os.WriteFile(path, append(raw, '\n'), statePerm) //nolint:gosec // no secrets
	}

	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	return nil
}

func listInstalls(deps env) error {
	state, err := readInstalls()
	if err != nil {
		return err
	}

	if len(state) == 0 {
		say.Printf(deps.stdout, "No programs installed.\n")
	}

	for _, pkg := range slices.Sorted(maps.Keys(state)) {
		for _, program := range state[pkg].Programs {
			note := ""

			_, statErr := os.Lstat(program.Path)
			if statErr != nil {
				note = " (missing)"
			}

			say.Printf(deps.stdout, "%s %s: %s at %s%s\n",
				pkg, state[pkg].Version, program.Name, program.Path, note)
		}
	}

	return nil
}

func uninstallCmd(_ context.Context, deps env, args []string) error {
	force := slices.Contains(args, flagForce)
	rest := slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == flagForce })

	if len(rest) != 1 || strings.HasPrefix(rest[0], "-") {
		return usageError("uninstall takes one package. " + usageOf(cmdUninstall))
	}

	state, err := readInstalls()
	if err != nil {
		return err
	}

	pkg, err := installedAs(state, rest[0])
	if err != nil {
		return err
	}

	for _, program := range state[pkg].Programs {
		err = removeProgram(deps, program, force)
		if err != nil {
			return err
		}
	}

	delete(state, pkg)

	work, err := installWork(pkg)
	if err == nil {
		removeAll(work)
	}

	return writeInstalls(state)
}

func removeProgram(deps env, program installedProgram, force bool) error {
	_, err := os.Lstat(program.Path)

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case !force && digestOf(program.Path) != program.SHA256:
		say.Printf(deps.stdout, "Warning: kept %s, which changed since rtly put it there: "+
			"delete it yourself if you do not want it.\n", program.Path)

		return nil
	}

	err = os.Remove(program.Path)
	if err != nil {
		return fmt.Errorf("remove %s: %w", program.Path, err)
	}

	say.Printf(deps.stdout, "Removed %s\n", program.Path)

	return nil
}

// installedAs finds the installed package a name means, by its full name or its last part.
func installedAs(state installs, asked string) (string, error) {
	text, _, _ := strings.Cut(asked, "@")

	var found []string

	for pkg := range state {
		if _, name := lock.SplitName(pkg); pkg == fetch.FullName(text) || name == text {
			found = append(found, pkg)
		}
	}

	if len(found) > 1 {
		slices.Sort(found)

		return "", fetch.Fail(fetch.ErrRefused, //nolint:wrapcheck // ours
			asked+" matches several installed packages: "+strings.Join(found, ", ")+
				". Give the full name")
	}

	if len(found) == 0 {
		return "", fetch.Fail(fetch.ErrRefused, //nolint:wrapcheck // ours
			"rtly install has not installed "+asked+": rtly install --list shows what it has. "+
				"To take a dependency out of a project, use rtly remove")
	}

	return found[0], nil
}

func programPackages() []string {
	state, err := readInstalls()
	if err != nil {
		return nil
	}

	return slices.Sorted(maps.Keys(state))
}

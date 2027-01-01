package main

import (
	"cmp"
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

	"github.com/rattlery/core/archive"
	core "github.com/rattlery/core/claims"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/swap"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	installEnv   = "RTLY_INSTALL"
	installsFile = "installed.json"
	lockfileName = "MODULE.bazel.lock"
	rattleName   = "rattle"
	bareBuild    = "BUILD"
	programPerm  = swap.DirPerm
	folderPerm   = swap.DirPerm
	statePerm    = swap.FilePerm
)

var (
	//nolint:staticcheck // a name
	errInstallHost = errors.New("Rattle builds only on x86-64 Linux with AVX2")
	errDamaged     = errors.New("the list of installed programs is damaged")
)

type installedProgram struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Version string `json:"version"`
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
}

type installedPackage struct {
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

	err = checkHost(ctx, cmdInstall)
	if err != nil {
		return err
	}

	err = checkBuildTools(ctx)
	if err != nil {
		return err
	}

	return installPackage(ctx, deps, opts)
}

func checkHost(ctx context.Context, command string) error {
	then := ""
	if command == cmdInstall {
		then = ", and copy the program from there"
	}

	return needHost(ctx, "run rtly "+command+" "+onLinux(ctx)+then)
}

// onLinux names where what this machine cannot do is done.
func onLinux(ctx context.Context) string {
	return "in " + wslFirst(ctx) + "a Linux VM or a CI job"
}

// needHost refuses a machine that cannot build, and says what to do instead.
func needHost(ctx context.Context, next string) error {
	host := thisMachine(ctx)

	err := toolchain.CheckPlatform(host.goos, host.goarch, host.cpuinfo)
	if err == nil {
		return nil
	}

	why := strings.TrimPrefix(err.Error(), toolchain.ErrUnsupported.Error()+": ")

	return reworded{
		error: fmt.Errorf("%w (%w)", errInstallHost, err),
		text:  errInstallHost.Error() + " (" + why + "): " + next,
	}
}

func inWSL(ctx context.Context) string {
	if thisMachine(ctx).goos == osWindows {
		return "in WSL 2 or "
	}

	return ""
}

// The toolchain is reported to work there: github.com/anthropics/rattle/issues/1736.
func wslFirst(ctx context.Context) string {
	if thisMachine(ctx).goos == osWindows {
		return "WSL 2, "
	}

	return ""
}

func checkBuildTools(ctx context.Context) error {
	if _, faked := ctx.Value(builderKey{}).(builder); faked {
		return nil
	}

	return claims.MissingBuildTools(lookBuildTool) //nolint:wrapcheck // worded by claims
}

// Bazel takes the C compiler from CC when it is set, so gcc is not needed then.
func lookBuildTool(name string) (string, error) {
	if compiler := os.Getenv("CC"); name == "gcc" && compiler != "" {
		return compiler, nil
	}

	return exec.LookPath(name) //nolint:wrapcheck // only asked whether it is there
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
	state, err := readInstalls(deps)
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

	work, err := newBuildFolder(text)
	if err != nil {
		return err
	}

	defer removeAll(work)

	all, root, err := fetchProgram(ctx, deps, client, work, text)
	if err != nil {
		return err
	}

	return buildInstall(ctx, deps, state, all, work, root, opts)
}

func buildInstall(
	ctx context.Context, deps env, state installs, fetched []fetch.Result, work, root string,
	opts installOpts,
) error {
	got := &fetched[0]
	// Bazel reads the registry offline only for what a lockfile names, so the last one built is kept.
	saved := filepath.Join(filepath.Dir(work), got.Version+".bazel.lock")

	bazelRun, all, err := loadPrograms(ctx, deps, ".", work, root, fetched, "Installing", saved)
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

	if !agent.Offline() {
		copyLockfile(filepath.Join(root, lockfileName), saved)
	}

	return placeBinaries(deps, got, root, programs, targets, opts)
}

// copyLockfile does nothing without one: an offline build then says what Bazel is missing.
func copyLockfile(from, to string) {
	data, err := os.ReadFile(from) //nolint:gosec // ours or Bazel's
	if err == nil {
		//nolint:errcheck,gosec // see above, both paths are ours
		_ = os.WriteFile(to, data, ownerFile)
	}
}

// loadPrograms readies Bazel for the unpacked package and lists its programs.
func loadPrograms(
	ctx context.Context, deps env, start, work, root string, fetched []fetch.Result,
	doing, saved string,
) (builder, []claims.Binary, error) {
	var none builder

	pkg := fetched[0].Name

	overrides, kept, err := pinModules(work, fetched)
	if err != nil {
		return none, nil, err
	}

	bazelRun, err := prepareBuild(ctx, deps, start, work, root)
	if err != nil {
		return none, nil, err
	}

	bazelRun = bazelRun.with(overrides)

	if saved != "" && agent.Offline() {
		copyLockfile(saved, filepath.Join(root, lockfileName))
	}

	say.Printf(
		deps.stdout,
		"%s %s runs its own build steps on this machine, as cargo install does.\n",
		doing, pkg,
	)

	err = kept.confirm(ctx, deps.stdout, bazelRun.query, root)
	if err != nil {
		return none, nil, err
	}

	all, err := listBinaries(ctx, bazelRun.query, root)

	return bazelRun, all, err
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
	ctx context.Context, deps env, client *fetch.Client, work, text string,
) ([]fetch.Result, string, error) {
	all, err := client.AddTree(ctx, work, text, true)
	if err != nil {
		return nil, "", err //nolint:wrapcheck // worded by fetch
	}

	verb := "Fetched"
	if agent.Offline() {
		verb = "Cached"
	}

	reportPackages(ctx, deps, client, all, slices.Repeat([]string{verb}, len(all)))

	root := unpacked(work, all[0].Name, all[0].Version)

	// Bazel's output links have these names, so a shipped one would pass as built.
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, "", fmt.Errorf("read the package: %w", err)
	}

	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "bazel-") {
			removeAll(filepath.Join(root, entry.Name()))
		}
	}

	if said := unsteer(root); said != "" {
		say.Printf(deps.stdout, "%s\n", said)
	}

	return all, root, nil
}

func unpacked(work, pkg, version string) string {
	owner, name := lock.SplitName(pkg)

	return filepath.Join(work, ".rtly", "pkgs", owner, name, version)
}

// pinModules writes each unpacked package the MODULE.bazel it was checked under.
func pinModules(work string, fetched []fetch.Result) ([]string, *authored, error) {
	var kept *authored

	pkg := fetched[0].Name

	rules := map[string]bool{}
	for i := range fetched {
		rules[fetched[i].Name] = fetch.RepoRules(fetched[i].Index)
	}

	file, err := lock.Read(work)
	if err != nil {
		return nil, nil, fmt.Errorf("lock: %w", err)
	}

	needed := slices.DeleteFunc(
		slices.Clone(file.Packages),
		func(row lock.Package) bool { return row.Name == pkg },
	)
	flags := make([]string, 0, len(needed))

	for _, dep := range file.Packages {
		folder := unpacked(work, dep.Name, dep.Version)

		var author bazel.Module

		if dep.Name == pkg {
			// A lockfile can name other sources for what an extension makes.
			err = os.RemoveAll(filepath.Join(folder, lockfileName))
			if err != nil {
				return nil, nil, fmt.Errorf("drop the lockfile of %s: %w", dep.Name, err)
			}

			author = bazel.ReadModule(bazel.WholeModule(folder))
		} else {
			flags = append(flags, "--override_module="+dep.ModuleName()+"="+folder)
		}

		repos := repoNames(folder, needed, rules[dep.Name])
		pinned := pinnedModule(&dep, needed, repos, &author)

		// Extensions cannot be written again, so such a file stays as long as it replaces nothing.
		if author.Extends && !replacesMore(author.Overrides, needed) {
			kept = &authored{
				pkg:    pkg,
				file:   filepath.Join(folder, moduleFile),
				pinned: pinned,
				reach:  reach(needed, repos, author.Deps),
				loaded: loadedRepos(folder),
			}

			continue
		}

		err = os.WriteFile(filepath.Join(folder, moduleFile), pinned, ownerFile)
		if err != nil {
			return nil, nil, fmt.Errorf("point Bazel at %s: %w", dep.Name, err)
		}
	}

	return flags, kept, nil
}

// authored is the author's own MODULE.bazel of pkg, kept until Bazel says what it resolves to.
type authored struct {
	pkg, file string
	// reach has, by each name the package may use, the module of a locked dependency or a tool.
	reach map[string]string
	// loaded has the names that the labels of the package point into.
	loaded []string
	pinned []byte
}

// reach takes the repo_name of each module, by module name, beside the module names themselves.
func reach(
	needed []lock.Package, repos map[string]string, theirs []bazel.Dep,
) map[string]string {
	out := map[string]string{}
	for i := range needed {
		out[needed[i].ModuleName()] = needed[i].ModuleName()
	}

	tools := pinnedTools()
	for _, dep := range otherModules(theirs)[:len(tools)] {
		out[dep.Name] = dep.Name
		out[cmp.Or(dep.Repo, dep.Name)] = dep.Name
	}

	for module, repo := range repos {
		out[repo] = module
	}

	return out
}

// loadedRepos names the repositories that the BUILD and .bzl files under folder point into.
func loadedRepos(folder string) []string {
	var out []string

	//nolint:errcheck // Bazel reports what it cannot read
	_ = filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		name := entry.Name()
		if err == nil && entry.Type().IsRegular() &&
			(strings.TrimSuffix(name, ".bazel") == bareBuild || strings.HasSuffix(name, ".bzl")) {
			text, _ := os.ReadFile(path) //nolint:gosec,errcheck // the checked package
			out = append(out, core.LabelRepos(string(text))...)
		}

		return nil
	})

	return out
}

// confirm writes the pinned file instead, unless Bazel resolves every name to its locked dependency.
func (a *authored) confirm(
	ctx context.Context, out io.Writer, query claims.Querier, root string,
) error {
	if a == nil {
		return nil
	}

	names, err := claims.RepoMapping(ctx, query, root)
	if err == nil && locked(names, a.reach, a.loaded) {
		say.Printf(out, "Building %s with its author's own MODULE.bazel.\n", a.pkg)

		return nil
	}

	say.Printf(out, "The MODULE.bazel of %s does not lead to the locked dependencies, "+
		"so it is built with the one rtly writes.\n", a.pkg)

	err = os.WriteFile(a.file, a.pinned, ownerFile)
	if err != nil {
		return fmt.Errorf("point Bazel at %s: %w", a.pkg, err)
	}

	return nil
}

func locked(names, reach map[string]string, loaded []string) bool {
	for name, module := range reach {
		// Bazel 8 and later end the repository of a module with "+", older ones with "~".
		repo, found := names[name]
		if (found || slices.Contains(loaded, name)) && repo != module+"+" && repo != module+"~" {
			return false
		}
	}

	return len(names) > 0
}

// replacesMore tells whether an override names a module that no --override_module flag replaces.
func replacesMore(overrides []string, needed []lock.Package) bool {
	return slices.ContainsFunc(overrides, func(module string) bool {
		return module != rattleName &&
			!slices.ContainsFunc(
				needed,
				func(row lock.Package) bool { return row.ModuleName() == module },
			)
	})
}

// repoNames gives, by module name, the repo_name that keeps the labels of the package in folder working.
func repoNames(folder string, needed []lock.Package, rules bool) map[string]string {
	// Only the checker writes this file, and core would read a shipped one before the author's own.
	shipped := filepath.Join(folder, core.AuthorFile)
	_ = os.RemoveAll(shipped) //nolint:errcheck // absent in most packages

	stated := filepath.Join(folder, archive.ManifestName)

	raw, err := os.ReadFile(stated) //nolint:gosec // the checked package
	if err != nil {
		return nil
	}

	man, code := manifest.Parse(raw)
	if code != "" {
		return nil
	}

	modules := map[string]string{}
	for i := range needed {
		modules[needed[i].Name] = needed[i].ModuleName()
	}

	resolved := map[string]string{}
	for _, dep := range man.Deps {
		resolved[dep.Name] = modules[lock.Moved(dep.Name)]
	}

	names := core.DirRepoNames(
		folder,
		man.Deps,
		core.Options{StatedNames: false, RepoRules: rules, Sources: nil},
	)

	return core.ModuleRepos(names, resolved)
}

// pinnedModule takes, by module name, the repo_name of each dependency that has one. From the
// author's file it takes the module's own name and the modules of other registries.
func pinnedModule(
	dep *lock.Package, needed []lock.Package, repos map[string]string, author *bazel.Module,
) []byte {
	var module strings.Builder

	fmt.Fprintf(&module, "module(name = %q, version = %q", dep.ModuleName(), dep.Version)

	if author.Repo != "" && author.Repo != dep.ModuleName() {
		fmt.Fprintf(&module, ", repo_name = %q", author.Repo)
	}

	_, _ = module.WriteString(")\n")

	taken := slices.Collect(maps.Values(repos))
	for _, other := range otherModules(author.Deps) {
		// A name rtly gives to a locked dependency is not also another module's.
		if !slices.Contains(taken, cmp.Or(other.Repo, other.Name)) {
			writeDep(&module, other)
		}
	}

	for _, other := range needed {
		if other.Name == dep.Name {
			continue
		}

		writeDep(&module, bazel.Dep{
			Name: other.ModuleName(), Version: other.Version, Repo: repos[other.ModuleName()],
		})
	}

	return []byte(module.String())
}

// otherModules is rattle and the rule sets at the versions the checker builds with, or higher
// where the author asks for that, and then the author's other modules that are not packages.
func otherModules(theirs []bazel.Dep) []bazel.Dep {
	out := pinnedTools()

	for _, dep := range theirs {
		index := slices.IndexFunc(out, func(have bazel.Dep) bool { return have.Name == dep.Name })

		switch {
		case index >= 0:
			out[index].Repo = dep.Repo
			if out[index].Version != "" &&
				manifest.CompareVersions(dep.Version, out[index].Version) > 0 {
				out[index].Version = dep.Version
			}
		// Without a version Bazel needs an override, and none is written.
		case dep.Version != "" && bazel.PackageName(dep.Name) == "":
			out = append(out, dep)
		default:
		}
	}

	return out
}

// pinnedTools is rattle and the rule sets that the checker's MODULE.bazel names.
func pinnedTools() []bazel.Dep {
	head, _, _ := strings.Cut(string(recheck.BazelModule("")), "local_path_override")

	return bazel.ReadModule(head).Deps
}

func writeDep(module *strings.Builder, dep bazel.Dep) {
	fmt.Fprintf(module, "bazel_dep(name = %q", dep.Name)

	if dep.Version != "" {
		fmt.Fprintf(module, ", version = %q", dep.Version)
	}

	if dep.Repo != "" {
		fmt.Fprintf(module, ", repo_name = %q", dep.Repo)
	}

	_, _ = module.WriteString(")\n")
}

// with adds flags before the last argument, which is the query or the target.
func (b builder) with(flags []string) builder {
	add := func(args []string) []string {
		last := len(args) - 1

		return slices.Concat(args[:last], flags, args[last:])
	}

	return builder{
		build: func(ctx context.Context, root string, args ...string) error {
			return b.build(ctx, root, add(args)...)
		},
		query: func(ctx context.Context, root string, args ...string) ([]byte, error) {
			return b.query(ctx, root, add(args)...)
		},
	}
}

func installFolder(pkg string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("find the cache folder: %w", err)
	}

	return filepath.Join(cache, "rtly", "install", bazel.ModuleName(pkg)), nil
}

// newBuildFolder is this install's own, so another one of the same package leaves it alone.
func newBuildFolder(text string) (string, error) {
	spec, err := fetch.ParseSpec(text)
	if err != nil {
		return "", err //nolint:wrapcheck // worded by fetch
	}

	parent, err := installFolder(spec.Full())
	if err != nil {
		return "", err
	}

	err = os.MkdirAll(parent, folderPerm)
	if err == nil {
		parent, err = os.MkdirTemp(parent, "build-*")
	}

	if err != nil {
		return "", fmt.Errorf("make work folder: %w", err)
	}

	return parent, nil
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

	programs := without(all, func(program claims.Binary) bool { return program.Harness })
	shipped := without(programs, func(program claims.Binary) bool { return program.Sample })

	chosen := slices.DeleteFunc(slices.Clone(all), func(program claims.Binary) bool {
		if bin != "" {
			return bin != programName(all, program) && bin != program.Dir+"/"+program.Name
		}

		return !slices.ContainsFunc(had.Programs, func(old installedProgram) bool {
			return old.Label == program.Label()
		})
	})

	switch {
	case bin != "" && len(chosen) != 1:
		return nil, noOneProgram(pkg, bin, len(chosen), all, programs)
	case len(chosen) > 0:
		return chosen, nil
	case len(shipped) == 1:
		return shipped, nil
	default:
		return nil, usageError(pkg + " has several programs: " + programNames(shipped) +
			". Pick one with --bin <name>")
	}
}

func noOneProgram(pkg, bin string, matches int, all, programs []claims.Binary) error {
	if matches == 0 {
		return usageError(pkg + " has no program " + bin + ". It has: " + programNames(programs))
	}

	return usageError(pkg + " has no single program " + bin + ". It has: " + programNames(all))
}

// without gives all but the programs drop picks, or all of them when none would be left.
func without(all []claims.Binary, drop func(claims.Binary) bool) []claims.Binary {
	left := slices.DeleteFunc(slices.Clone(all), drop)
	if len(left) == 0 {
		return all
	}

	return left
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

// safeNames refuses a program whose name would leave the folder it goes to.
func safeNames(pkg string, programs []claims.Binary) error {
	for _, program := range programs {
		if strings.ContainsAny(program.Name, `/\`) || strings.Contains(program.Name, "..") ||
			program.Dir != "" && !filepath.IsLocal(program.Dir) {
			why := pkg + " names a program " + say.Clean(program.Label()) +
				", which is not a safe file name, so nothing was installed"

			return fetch.Fail(fetch.ErrRefused, why) //nolint:wrapcheck // ours
		}
	}

	return nil
}

func installedAt(had installedPackage, label string) string {
	for _, old := range had.Programs {
		if old.Label == label {
			return old.Path
		}
	}

	return ""
}

// installTargets says where each program goes, and stops before the build at a file that is not ours.
func installTargets(
	deps env, state installs, pkg string, programs []claims.Binary, opts installOpts,
) ([]string, error) {
	dir, err := binDir(opts.to)
	if err != nil {
		return nil, err
	}

	err = safeNames(pkg, programs)
	if err != nil {
		return nil, err
	}

	targets := make([]string, 0, len(programs))

	for _, program := range programs {
		target := filepath.Join(dir, program.Name)
		if opts.to == "" {
			target = cmp.Or(installedAt(state[pkg], program.Label()), target)
		}

		if slices.Contains(targets, target) {
			why := "two programs of " + pkg + " would both be written to " + target +
				": install one at a time with --bin"

			return nil, fetch.Fail(fetch.ErrRefused, why) //nolint:wrapcheck // ours
		}

		why := inTheWay(state, pkg, program.Label(), target)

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
func inTheWay(state installs, pkg, label, target string) string {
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
			case program.Label != label:
				return "is the program " + program.Label + " of this package"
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
func prepareBuild(ctx context.Context, deps env, start, work, root string) (builder, error) {
	var run builder

	err := bazel.WriteRC(root, []byte(strings.Join(bazel.RegistryLines(), "\n")+"\n"))
	if err != nil {
		return run, err //nolint:wrapcheck // worded by bazel
	}

	always := func() bool { return true }
	tell := func(line string) { say.Printf(deps.stdout, "%s\n", line) }

	err = fetchToolchain(ctx, deps, start, always, 0, tell)
	if err != nil {
		return run, err
	}

	run, ok := ctx.Value(builderKey{}).(builder)
	if !ok {
		run = realBazel(filepath.Join(work, "bazel"))
	}

	return run, nil
}

func listBinaries(ctx context.Context, query claims.Querier, root string) ([]claims.Binary, error) {
	all, err := claims.Binaries(ctx, query, root)
	if err != nil {
		return nil, err //nolint:wrapcheck // worded by claims and the runner
	}

	return all, nil
}

func buildBinaries(
	ctx context.Context, deps env, run claims.Runner, root string, programs []claims.Binary,
) error {
	cache := openProofCache(deps, deps.stdout, freeBytes)
	run = cache.runner(run)

	for _, program := range programs {
		say.Printf(deps.stdout, "Building %s.\n", program.Name)

		err := claims.BuildBinary(ctx, run, root, program)
		if err != nil {
			return err //nolint:wrapcheck // worded by claims and the runner
		}
	}

	cache.built()

	return nil
}

// realBazel keeps its output in this install's folder, which goes when the install ends.
func realBazel(output string) builder {
	return builder{
		build: func(ctx context.Context, root string, args ...string) error {
			return streamBazel(ctx, output, root, args)
		},
		query: func(ctx context.Context, root string, args ...string) ([]byte, error) {
			return queryBazel(ctx, output, root, args)
		},
	}
}

func bazelCommand(ctx context.Context, output, root string, args []string) (*exec.Cmd, error) {
	path, err := exec.LookPath("bazel")
	if err != nil {
		return nil, fmt.Errorf(
			"%w: bazel. To fix it, %s",
			claims.ErrNoPrograms,
			claims.BazelInstall,
		)
	}

	if agent.Offline() {
		// --nofetch still asks the registry, and cannot set up repositories in a new output folder.
		block := filepath.Join(filepath.Dir(output), "downloader.cfg")

		err = os.WriteFile(block, []byte("block *\n"), ownerFile)
		if err != nil {
			return nil, fmt.Errorf("stop Bazel's downloads: %w", err)
		}

		args = append([]string{args[0], "--downloader_config=" + block}, args[1:]...)
	}

	// Bazel's server would otherwise idle for hours after each install.
	args = append(
		[]string{"--max_idle_secs=15", "--output_base=" + output},
		claims.Args(root, args)...)

	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // path from LookPath
	cmd.Dir, cmd.Stderr = root, os.Stderr

	cmd.Env = append(os.Environ(), noWrapper)

	return cmd, nil
}

func queryBazel(ctx context.Context, output, root string, args []string) ([]byte, error) {
	cmd, err := bazelCommand(ctx, output, root, args)
	if err != nil {
		return nil, err
	}

	out, err := cmd.Output()
	if err != nil {
		return out, fetch.Fail(fetch.ErrRefused, //nolint:wrapcheck // ours
			"bazel could not list the programs, so nothing was installed: "+
				"see its output above"+offlineBazel())
	}

	return out, nil
}

func offlineBazel() string {
	if !agent.Offline() {
		return ""
	}

	return ". Offline, Bazel downloads nothing: if something is missing, " +
		"run the same rtly command once online"
}

// streamBazel shows the build as it runs, since it can take long.
func streamBazel(ctx context.Context, output, root string, args []string) error {
	cmd, err := bazelCommand(ctx, output, root, args)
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
			"the build failed, so nothing was installed: see Bazel's output above"+offlineBazel())
	}

	return nil
}

func placeBinaries(
	deps env, got *fetch.Result, root string,
	programs []claims.Binary, targets []string, opts installOpts,
) error {
	return changeInstalls(deps, func(state installs) error {
		for idx, program := range programs {
			target := targets[idx]

			// Another install may have taken the name while this one was building.
			why := inTheWay(state, got.Name, program.Label(), target)
			if why != "" && !opts.force {
				return fetch.Fail(fetch.ErrRefused, target+" "+why+
					", so it was left alone: pass --force to replace it, or --to another folder")
			}

			err := copyProgram(filepath.Join(root, filepath.FromSlash(program.Path())), target)
			if err != nil {
				return err
			}

			record(state, got.Name, &installedProgram{
				Name: program.Name, Label: program.Label(), Version: got.Version,
				Path: target, SHA256: digestOf(target),
			})

			say.Printf(
				deps.stdout,
				"Installed %s from %s %s to %s\n",
				program.Name,
				got.Name,
				got.Version,
				target,
			)
			warnOffPath(deps, filepath.Dir(target))
			warnSameName(deps, target)
		}

		return nil
	})
}

// record gives the file to this package alone.
func record(state installs, pkg string, program *installedProgram) {
	for owner, entry := range state {
		entry.Programs = slices.DeleteFunc(entry.Programs, func(old installedProgram) bool {
			return old.Path == program.Path
		})
		state[owner] = entry
	}

	entry := state[pkg]
	entry.Programs = append(entry.Programs, *program)
	state[pkg] = entry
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

	temp, err := swap.Temp(filepath.Dir(target), ".rtly-", programPerm)
	if err != nil {
		return fmt.Errorf("write %s: %w", target, err)
	}

	defer func() { _ = os.Remove(temp.Name()) }() //nolint:errcheck // gone once renamed

	_, err = io.Copy(temp, source)

	err = errors.Join(err, temp.Close())
	if err == nil {
		err = swap.MoveProgram(temp.Name(), target)
	}

	if swap.HeldByAnother(err) {
		return fmt.Errorf("write %s: if it is running, stop it and run this again: %w", target, err)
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

// warnSameName names another program on PATH that this one hides, or that hides it.
func warnSameName(deps env, target string) {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" || filepath.Clean(dir) == filepath.Dir(target) {
			continue
		}

		other, err := exec.LookPath(filepath.Join(dir, filepath.Base(target)))
		if err == nil {
			say.Printf(deps.stdout, "Warning: %s has the same name as %s: your PATH decides "+
				"which one runs.\n", target, other)

			return
		}
	}
}

func installsPath() (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find the config folder: %w", err)
	}

	return filepath.Join(config, "rtly", installsFile), nil
}

func loadInstalls() (installs, error) {
	path, err := installsPath()
	if err != nil {
		return nil, err
	}

	state := installs{}

	raw, err := os.ReadFile(path) //nolint:gosec // our own file
	if errors.Is(err, fs.ErrNotExist) {
		return state, nil
	}

	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	err = json.Unmarshal(raw, &state)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", errDamaged, path, err)
	}

	if state == nil {
		state = installs{}
	}

	return state, nil
}

// readInstalls moves a damaged list aside, so it blocks no command.
func readInstalls(deps env) (installs, error) {
	state, err := loadInstalls()
	if !errors.Is(err, errDamaged) {
		return state, err
	}

	path, pathErr := installsPath()
	if pathErr != nil {
		return nil, pathErr
	}

	aside := path + ".broken"

	moveErr := os.Rename(path, aside)
	if moveErr != nil {
		return nil, fmt.Errorf("%w: %w", err, moveErr)
	}

	say.Printf(deps.stdout, "Warning: %s was damaged and is now %s, so rtly no longer knows "+
		"what it installed. Install again, with --force where the program is still there.\n",
		path, aside)

	return installs{}, nil
}

// changeInstalls rereads the list under a lock, so installs that run at once all stay in it.
func changeInstalls(deps env, change func(installs) error) error {
	path, err := installsPath()
	if err != nil {
		return err
	}

	err = fetch.Locked(path, func() error {
		state, readErr := readInstalls(deps)
		if readErr != nil {
			return readErr
		}

		changeErr := change(state)

		return errors.Join(changeErr, writeInstalls(path, state))
	})

	return err //nolint:wrapcheck // worded by the change
}

func writeInstalls(path string, state installs) error {
	maps.DeleteFunc(
		state,
		func(_ string, entry installedPackage) bool { return len(entry.Programs) == 0 },
	)

	raw, err := json.MarshalIndent(state, "", "  ")
	if err == nil {
		err = fetch.Replace(path, append(raw, '\n'))
	}

	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	return nil
}

func listInstalls(deps env) error {
	state, err := readInstalls(deps)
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
				pkg, program.Version, program.Name, program.Path, note)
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

	var pkg string

	err := changeInstalls(deps, func(state installs) error {
		var err error

		pkg, err = installedAs(state, rest[0])
		if err != nil {
			return err
		}

		var (
			kept   []installedProgram
			failed error
		)

		for _, program := range state[pkg].Programs {
			gone := removeProgram(deps, &program, force)
			if gone != nil {
				kept = append(kept, program)
				failed = errors.Join(failed, gone)
			}
		}

		state[pkg] = installedPackage{Programs: kept}

		if failed != nil {
			return fmt.Errorf("%w\nClose what is using it, then run rtly uninstall %s again "+
				"or delete the file yourself", failed, rest[0])
		}

		return nil
	})
	if err != nil {
		return err
	}

	// What a build that was cut short left behind.
	folder, err := installFolder(pkg)
	if err == nil {
		removeAll(folder)
	}

	return nil
}

func removeProgram(deps env, program *installedProgram, force bool) error {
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
		if _, name := lock.SplitName(pkg); pkg == text || name == text {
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
			"rtly install has not installed \""+asked+"\": rtly install --list shows what it has. "+
				"To take a dependency out of a project, use rtly remove")
	}

	return found[0], nil
}

func programPackages() []string {
	state, err := loadInstalls()
	if err != nil {
		return nil
	}

	return slices.Sorted(maps.Keys(state))
}

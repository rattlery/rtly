package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/progress"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const installToolchain = "rtly toolchain install"

const toolchainUsage = "Usage: rtly toolchain install [--json] [--bazelrc <file>] | " +
	"rtly toolchain std [off] | rtly toolchain pin <version> | rtly toolchain list | " +
	"rtly toolchain remove <version> | rtly toolchain compare"

func toolchainCmd(ctx context.Context, deps env, args []string) error {
	switch args[0] {
	case wordInstall:
		return toolchainInstall(ctx, deps, args[1:])
	case wordStd:
		return toolchainStd(ctx, deps, args[1:])
	case wordPin:
		return toolchainPin(ctx, deps, args[1:])
	case cmdList:
		return toolchainList(deps, args[1:])
	case cmdRemove:
		return toolchainRemove(deps, args[1:])
	case wordCompare:
		return toolchainCompare(ctx, deps, args[1:])
	}

	return usageError("unknown toolchain command " + args[0] + ". " + toolchainUsage)
}

func toolchainPin(ctx context.Context, deps env, args []string) error {
	if len(args) != 1 || !config.ValidVersion(args[0]) {
		return usageError(toolchainUsage)
	}

	_, err := fetch.ParseSpec(toolchain.Package + "@" + args[0])
	if err != nil {
		return usageError(args[0] + " is not a toolchain version: use x.y.z, such as 0.1.1")
	}

	err = config.SetToolchain(".", args[0])
	if err != nil {
		return err //nolint:wrapcheck // worded by config
	}

	deps.put("toolchain", args[0])
	deps.put("file", config.FileName)
	say.Printf(deps.stdout, "Pinned the toolchain to %s in %s.\n", args[0], config.FileName)
	warnUnlisted(ctx, deps, args[0])

	return nil
}

const pinLookup = 2 * time.Second

// warnUnlisted asks the hub briefly, or offline its saved answer, and says nothing without one.
func warnUnlisted(ctx context.Context, deps env, version string) {
	if deps.client == nil {
		return
	}

	client, err := newFetch(deps)
	if err != nil {
		return
	}

	client.GiveUp = time.Now().Add(pinLookup)
	client.Notes, client.Warnings = nil, nil

	lookup, cancel := context.WithTimeout(ctx, pinLookup)
	defer cancel()

	doc, err := readPackage(lookup, client, toolchain.Package)
	if err != nil || len(doc.Versions) == 0 || doc.version(version).Version != "" {
		return
	}

	warn(deps, []string{"the hub lists no toolchain " + version + ": the newest is " + doc.Latest})
}

func toolchainScope(start, root string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", usageError(err.Error())
	}

	for {
		for _, name := range []string{config.FileName, pack.ManifestFile} {
			_, statErr := os.Stat(filepath.Join(dir, name))
			if !errors.Is(statErr, fs.ErrNotExist) {
				return dir, nil
			}
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return root, nil
		}

		dir = parent
	}
}

type machineKey struct{}

type machine struct{ goos, goarch, cpuinfo, meminfo string }

// thisMachine is the host the toolchain is for, unless a test put another in ctx.
func thisMachine(ctx context.Context) machine {
	if host, ok := ctx.Value(machineKey{}).(machine); ok {
		return host
	}

	return machine{
		goos: runtime.GOOS, goarch: runtime.GOARCH,
		cpuinfo: "/proc/cpuinfo", meminfo: "/proc/meminfo",
	}
}

func toolchainOptions(ctx context.Context, deps env, start string) (toolchain.Options, error) {
	var none toolchain.Options

	root, err := toolchain.DefaultRoot()
	if err != nil {
		return none, err //nolint:wrapcheck // worded by toolchain
	}

	dir, err := toolchainScope(start, root)
	if err != nil {
		return none, err
	}

	cfg, err := config.Load(dir)
	if err != nil {
		return none, err //nolint:wrapcheck // worded by config
	}

	client, err := newFetch(deps)
	if err != nil {
		return none, err
	}

	client.ShownLevel = shownLevel(client)

	host := thisMachine(ctx)

	return toolchain.Options{
		Hub:     client,
		Out:     io.Discard,
		Dir:     dir,
		Root:    root,
		Pin:     cfg.Toolchain,
		Cpuinfo: host.cpuinfo,
		GOOS:    host.goos,
		GOARCH:  host.goarch,
		Search:  os.Getenv("PATH"),
		JSON:    false,

		NeedsOverride: false,
		OverridePath:  "",
		Progress:      deps.progress,
		Workspace:     "",
	}, nil
}

// lacksToolchain tells that proving dir needs a toolchain that is not here.
func lacksToolchain(dir string) func() bool {
	return func() bool {
		_, err := os.Stat(filepath.Join(dir, pack.ManifestFile))

		return (err == nil || claims.HasSource(dir)) &&
			claims.Lacking(dir) &&
			claims.MissingPrograms(dir, exec.LookPath) == nil
	}
}

// canFetch tells that every blocker is a missing toolchain that rtly can get for dir.
func canFetch(ctx context.Context, deps env, dir string, blockers []error) bool {
	host := thisMachine(ctx)

	return deps.canPublish && !agent.LocalCompiler() &&
		!slices.ContainsFunc(blockers, func(err error) bool { return !claims.NoToolchain(err) }) &&
		toolchain.CheckPlatform(host.goos, host.goarch, host.cpuinfo) == nil &&
		lacksToolchain(dir)()
}

// keptOwn names the programs install left alone because they are the user's.
func keptOwn(deps env, root string) {
	for _, tool := range []string{rattleName, anttTool} {
		if path := toolchain.Own(root, tool); path != "" {
			deps.errlog.Printf(
				"Note: kept your own %s, so it is not linked to the toolchain.",
				path,
			)
		}
	}
}

// install gets the toolchain for start and tells the size before the download.
func install(
	ctx context.Context, deps env, start string, patience time.Duration, tell func(string),
) (toolchain.Options, error) {
	opts, err := toolchainOptions(ctx, deps, start)
	if err != nil {
		return opts, err
	}

	err = toolchain.CheckPlatform(opts.GOOS, opts.GOARCH, opts.Cpuinfo)
	if err != nil {
		return opts, err //nolint:wrapcheck // worded by toolchain
	}

	// Install unpacks a cached archive without a download, so the yes comes first.
	err = beforeDownload(ctx, deps, opts.Dir, opts.Root)
	if err != nil {
		return opts, err
	}

	if patience > 0 {
		opts.Hub.GiveUp = hub.Now().Add(patience)
	}

	opts.Hub.Downloading = func(size int64) error {
		tell(fmt.Sprintf("Downloading the Rattle toolchain (%s unpacked) into %s, once.",
			progress.Size(size), opts.Root))

		return nil
	}

	err = toolchain.Install(ctx, &opts)

	return opts, err //nolint:wrapcheck // worded by toolchain
}

// fetchToolchain installs the toolchain when none is here. A failure leaves the command to say
// what is missing, except for a download that fails its checks.
func fetchToolchain(
	ctx context.Context, deps env, start string, needed func() bool, patience time.Duration,
	tell func(string),
) error {
	if !deps.canPublish {
		return nil
	}

	if agent.LocalCompiler() {
		return lacksOwn(start, needed)
	}

	root, err := toolchain.DefaultRoot()
	if err == nil && (toolchainOnPath(root) || claims.OwnRattle() != "" || !needed()) {
		return nil
	}

	opts, err := install(ctx, deps, start, patience, tell)

	return afterInstall(deps, root, opts.Root, err)
}

// lacksOwn stops at once when a compiler is needed and the user has built none.
func lacksOwn(start string, needed func() bool) error {
	if claims.OwnRattle() != "" || !needed() {
		return nil
	}

	_, err := claims.Toolchain(start)
	if errors.Is(err, claims.ErrNoOwn) {
		return claims.ErrNoOwn
	}

	return nil
}

// afterInstall keeps only a failed check, and leaves the rest for the command to say.
func afterInstall(deps env, home, root string, err error) error {
	var refused noCompilerError

	switch {
	case errors.As(err, &refused):
		return refused
	case err == nil:
		keptOwn(deps, root)
		toolchainOnPath(root)
	case errors.Is(err, claims.ErrNoOwn):
		return claims.ErrNoOwn
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, toolchain.ErrVerify):
		return err
	case home != "" && toolchainOnPath(home):
		// Another rtly installed it while this one failed.
	case !errors.Is(err, toolchain.ErrUnsupported):
		deps.errlog.Printf("Warning: could not get the Rattle toolchain: %v", err)
	default:
	}

	return nil
}

// toolchainOnPath puts an installed toolchain last on PATH when none is there, and tells
// whether one is on PATH afterwards.
func toolchainOnPath(root string) bool {
	found := func() bool { return onPath(anttTool) || onPath("rattle") }
	if found() || agent.LocalCompiler() {
		return found()
	}

	bin := filepath.Join(root, "bin")

	_, err := os.Stat(filepath.Join(bin, anttTool))
	if err != nil {
		return false
	}

	path := bin
	// An empty entry would put the current folder on PATH.
	if old := os.Getenv("PATH"); old != "" {
		path = old + string(os.PathListSeparator) + bin
	}

	err = os.Setenv("PATH", path)
	if err != nil {
		return false
	}

	return found()
}

func onPath(name string) bool {
	_, err := exec.LookPath(name)

	return err == nil
}

// bazelrcArgs reads the flags of toolchain install.
type installFlags struct {
	bazelrc string
	asJSON  bool
}

func bazelrcArgs(args []string) (installFlags, error) {
	got := installFlags{bazelrc: "", asJSON: false}

	for index := 0; index < len(args); index++ {
		flag, value, joined := strings.Cut(args[index], "=")

		switch {
		case args[index] == flagJSON:
			got.asJSON = true
		case flag != flagBazelrc:
			return got, usageError(toolchainUsage)
		default:
			if !joined {
				if index+1 == len(args) || strings.HasPrefix(args[index+1], "-") {
					return got, usageError(toolchainUsage)
				}

				index++
				value = args[index]
			}

			if value == "" {
				return got, usageError(noFileName)
			}

			file, err := fromHome(value)
			if err != nil {
				return got, err
			}

			got.bazelrc = file
		}
	}

	return got, nil
}

// fromHome expands the ~/ that a shell leaves in --bazelrc=~/file.
func fromHome(file string) (string, error) {
	rest, tilde := strings.CutPrefix(file, "~")
	if !tilde {
		return file, nil
	}

	rest, below := strings.CutPrefix(filepath.ToSlash(rest), "/")

	home, err := os.UserHomeDir()
	if err != nil || !below || rest == "" {
		return "", usageError(
			flagBazelrc + " cannot take " + file + ": give the full path of a file",
		)
	}

	return filepath.Join(home, rest), nil
}

// noteRattleHome says which Rattle builds use. With --bazelrc, writeBazelrc has said it.
func noteRattleHome(deps env, bazelrc string) {
	if own := claims.OwnRattle(); own != "" && bazelrc == "" {
		deps.errlog.Printf("Note: builds still use the Rattle in RATTLE_HOME (%s).", own)
	}
}

// wireToolchain hands the installed toolchain to the project, the way that was asked for.
func wireToolchain(
	ctx context.Context, deps env, opts *toolchain.Options, bazelrc, served string,
) error {
	switch {
	case bazelrc != "":
		return writeBazelrc(ctx, deps, opts, bazelrc)
	case served != "":
		sayStaleRC(deps, opts, served)
	case opts.Workspace != "":
		useToolchain(deps, opts)
	default:
	}

	return nil
}

func toolchainInstall(ctx context.Context, deps env, args []string) error {
	flags, err := bazelrcArgs(args)
	if err != nil {
		return err
	}

	opts, err := toolchainOptions(ctx, deps, ".")
	if err != nil {
		return err
	}

	opts.Out, opts.JSON = deps.stdout, flags.asJSON
	opts.Hub.Downloading = func(int64) error { return unsettled(ctx) }

	served := servedByRC(flags.bazelrc)
	opts.NeedsOverride = flags.bazelrc == "" && served == "" && claims.NeedsOverride(".")

	if opts.NeedsOverride {
		opts.OverridePath = claims.Link
	}

	err = toolchain.Install(ctx, &opts)
	if err != nil {
		return installRefusal(ctx, err)
	}

	rememberYes()

	err = wireToolchain(ctx, deps, &opts, flags.bazelrc, served)
	if err != nil {
		return err
	}

	keptOwn(deps, opts.Root)

	shareProjectCache(deps, flags)

	noteRattleHome(deps, flags.bazelrc)

	if note := claims.ToolchainNote(exec.LookPath); note != "" {
		deps.errlog.Println(note)
	}

	offerAfterInstall(deps, flags)

	return nil
}

func installRefusal(ctx context.Context, err error) error {
	if !errors.Is(err, toolchain.ErrUnsupported) {
		return err
	}

	refused := needHost(ctx, "run this "+onLinux(ctx)+". rtly init --ci is for publishing")
	if refused != nil {
		return refused
	}

	return err
}

func offerAfterInstall(deps env, flags installFlags) {
	line := offerStd(".")
	if flags.asJSON || !deps.canPublish || line == "" || standardKept() {
		return
	}

	say.Printf(deps.stdout, "%s\n%s\n", firstBuild, line)
}

func shareProjectCache(deps env, flags installFlags) {
	here, err := os.Getwd()
	if err != nil || flags.bazelrc != "" {
		return
	}

	root, err := core.Workspace(here)
	if err != nil {
		return
	}

	if flags.asJSON {
		deps.stdout = deps.errlog.Writer()
	}

	shareBazelCache(deps, root, editInCI())
}

// editInCI leaves .bazelrc as the tag has it in a CI job, which publishes its checkout.
func editInCI() bazel.RCEdit {
	if os.Getenv("CI") != "" {
		return bazel.KeepRC
	}

	return bazel.AddImport
}

func shownLevel(client *fetch.Client) func(context.Context, string, string, string) string {
	return func(ctx context.Context, name, version, logged string) string {
		doc, err := readPackage(ctx, client, name)
		if err != nil {
			return logged
		}

		ver := doc.version(version)

		got := standingOf(ver.Tier, ver.Via, ver.Recheck)
		enforce(ctx, client, name, version, &got)

		return shownTier(logged, got)
	}
}

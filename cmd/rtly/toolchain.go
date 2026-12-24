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
	"time"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/progress"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const toolchainUsage = "Usage: rtly toolchain install [--json] | rtly toolchain pin <version> | " +
	"rtly toolchain list | rtly toolchain remove <version>"

func toolchainCmd(ctx context.Context, deps env, args []string) error {
	switch args[0] {
	case wordInstall:
		return toolchainInstall(ctx, deps, args[1:])
	case wordPin:
		return toolchainPin(deps, args[1:])
	case cmdList:
		return toolchainList(deps, args[1:])
	case cmdRemove:
		return toolchainRemove(deps, args[1:])
	}

	return usageError("unknown toolchain command " + args[0] + ". " + toolchainUsage)
}

func toolchainPin(deps env, args []string) error {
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

	say.Printf(deps.stdout, "Pinned the toolchain to %s in %s.\n", args[0], config.FileName)

	return nil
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

type machine struct{ goos, goarch, cpuinfo string }

// thisMachine is the host the toolchain is for, unless a test put another in ctx.
func thisMachine(ctx context.Context) machine {
	if host, ok := ctx.Value(machineKey{}).(machine); ok {
		return host
	}

	return machine{goos: runtime.GOOS, goarch: runtime.GOARCH, cpuinfo: "/proc/cpuinfo"}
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

		return (err == nil || claims.HasSource(dir)) && claims.Lacking(dir) &&
			claims.MissingPrograms(dir, exec.LookPath) == nil
	}
}

// canFetch tells that every blocker is a missing toolchain that rtly can get for dir.
func canFetch(ctx context.Context, deps env, dir string, blockers []error) bool {
	host := thisMachine(ctx)

	return deps.canPublish &&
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

	if patience > 0 {
		opts.Hub.GiveUp = hub.Now().Add(patience)
	}

	opts.Hub.Downloading = func(size int64) {
		tell(fmt.Sprintf("Downloading the Rattle toolchain (%s unpacked) into %s, once.",
			progress.Size(size), opts.Root))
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

	root, err := toolchain.DefaultRoot()
	if err == nil && (toolchainOnPath(root) || claims.OwnRattle() != "" || !needed()) {
		return nil
	}

	opts, err := install(ctx, deps, start, patience, tell)

	return afterInstall(deps, root, opts.Root, err)
}

// afterInstall keeps only a failed check, and leaves the rest for the command to say.
func afterInstall(deps env, home, root string, err error) error {
	switch {
	case err == nil:
		keptOwn(deps, root)
		toolchainOnPath(root)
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
	if found() {
		return true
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

func toolchainInstall(ctx context.Context, deps env, args []string) error {
	asJSON := false

	for _, arg := range args {
		if arg != "--json" {
			return usageError(toolchainUsage)
		}

		asJSON = true
	}

	opts, err := toolchainOptions(ctx, deps, ".")
	if err != nil {
		return err
	}

	opts.Out, opts.JSON, opts.NeedsOverride = deps.stdout, asJSON, claims.NeedsOverride(".")

	if opts.NeedsOverride {
		opts.OverridePath = claims.Link
	}

	err = toolchain.Install(ctx, &opts)
	if err != nil {
		return err //nolint:wrapcheck // worded by toolchain
	}

	if opts.Workspace != "" {
		useToolchain(deps, &opts)
	}

	keptOwn(deps, opts.Root)

	if own := claims.OwnRattle(); own != "" {
		deps.errlog.Printf("Note: builds still use the Rattle in RATTLE_HOME (%s).", own)
	}

	if note := claims.ToolchainNote(exec.LookPath); note != "" {
		deps.errlog.Println(note)
	}

	return nil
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

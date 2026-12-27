package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/projlock"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
	"golang.org/x/mod/semver"
)

const (
	wordStd  = "std"
	wordOff  = "off"
	stdUndo  = "Undo: rtly toolchain std off"
	cleanOld = "Run bazel clean in projects already built with it."
	noStd    = "This compiler has no ready-made standard library, " +
		"so it will be proved on this machine.\n"
	disputed = "disputed: "
)

var errNoHome = errors.New("this account has no home folder for the standard library")

var errStdStopped = errors.New(
	"stopped before the standard library was in place: run rtly toolchain std again to resume")

func toolchainStd(ctx context.Context, deps env, args []string) error {
	off := len(args) == 1 && args[0] == wordOff
	if len(args) != 0 && !off {
		return usageError(toolchainUsage)
	}

	here, err := os.Getwd()
	if err != nil {
		return usageError(err.Error())
	}

	project, err := core.Workspace(here)
	if err != nil {
		return usageError("rtly toolchain std works in a project with MODULE.bazel")
	}

	if off {
		return stdOff(deps, project)
	}

	err = stdOn(ctx, deps, project)
	if err != nil && ctx.Err() != nil {
		return errStdStopped
	}

	return err
}

func stdOn(ctx context.Context, deps env, project string) error {
	err := needHost(ctx, "run rtly toolchain std "+inWSL(ctx)+"on Linux")
	if err != nil {
		return err
	}

	opts, err := toolchainOptions(ctx, deps, project)
	if err != nil {
		return err
	}

	version, lib, err := toolchain.FindStd(ctx, &opts)
	if err != nil {
		return err //nolint:wrapcheck // worded by toolchain
	}

	if lib == nil {
		say.Printf(deps.stdout, noStd)

		return nil
	}

	dest := bazel.StdDir(version)
	if dest == "" {
		return errNoHome
	}

	if reason := dispute(ctx, opts.Hub, version); reason != "" {
		return errors.Join(fmt.Errorf(
			"%w: toolchain %s is disputed: %s. Its standard library is not used. %s",
			toolchain.ErrRefused, version, reason, cleanOld),
			removeStd(dest), dropStdOf(project, version))
	}

	got := "Downloaded and checked"
	if toolchain.MarkedStd(dest) == lib.SHA256 {
		got = "Already downloaded:"
	}

	err = fetchStd(ctx, deps, opts.Hub, lib, version, dest)
	if errors.Is(err, fetch.ErrNoStd) {
		say.Printf(deps.stdout, noStd)

		return nil
	}

	if err != nil {
		return err
	}

	return useStd(ctx, deps, project, version, dest, got)
}

// lockedStd runs remove unless a download holds the standard library's lock, and says so then.
func lockedStd(deps env, remove func() error) (bool, error) {
	release, busy := projlock.Try(
		filepath.Join(bazel.StdDir(""), toolchain.StdLock), "rtly toolchain")
	if busy != "" {
		deps.errlog.Printf("Warning: %s is downloading a standard library, so the files stay. "+
			"Run rtly cache clean when it has finished.", busy)

		return false, nil
	}

	defer release()

	return true, remove()
}

// removeAllStd empties the folder of standard libraries but for the lock the caller holds.
func removeAllStd() error {
	parent := bazel.StdDir("")

	entries, err := os.ReadDir(parent)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("remove %s: %w", parent, err)
	}

	for _, entry := range entries {
		if entry.Name() == toolchain.StdLock {
			continue
		}

		err = removeStd(filepath.Join(parent, entry.Name()))
		if err != nil {
			return err
		}
	}

	return nil
}

func removeOlderStd(deps env, version string) error {
	older := slices.DeleteFunc(stdVersions(), func(other string) bool {
		return semver.Compare("v"+other, "v"+version) >= 0
	})
	if len(older) == 0 {
		return nil
	}

	done, err := lockedStd(deps, func() error {
		for _, one := range older {
			err := removeStd(bazel.StdDir(one))
			if err != nil {
				return err
			}
		}

		return nil
	})
	if done && err == nil {
		say.Printf(deps.stdout, "Removed the standard library of older toolchain %s. "+
			"A project still on it proves it on this machine, or takes it again with "+
			"rtly toolchain std.\n", strings.Join(older, ", "))
	}

	return err
}

func fetchStd(
	ctx context.Context,
	deps env,
	client *fetch.Client,
	lib *toolchain.StdLib,
	version, dest string,
) error {
	if toolchain.MarkedStd(dest) != lib.SHA256 {
		say.Printf(deps.stdout, "Downloading the standard library for toolchain %s (%s).\n",
			version, gigabytes(lib.Size))
	}

	get := toolchain.StdFetch{
		Hub: client, Lib: lib, Dest: dest, Out: deps.progress, Free: freeBytes,
	}

	err := get.Run(ctx)
	if err != nil {
		return fmt.Errorf("%w. Your project's files are unchanged", err)
	}

	return nil
}

func useStd(
	ctx context.Context, deps env, project, version, dest, got string,
) error {
	err := bazel.Writable(dest)
	if err != nil {
		return fmt.Errorf("%w: cannot use %s: %w", toolchain.ErrRefused, dest, err)
	}

	own, err := bazel.UseStd(project, version)
	if err != nil {
		return err //nolint:wrapcheck // worded by bazel
	}

	fetch.IgnoreInstalled(project)
	warnGit(ctx, deps, filepath.Join(project, ".rtly", "std.bazelrc"))

	say.Printf(deps.stdout, "%s the standard library for toolchain %s.\n"+
		"Rattlery built and checked it on its own builder with Anthropic's compiler. "+
		"Your code is proved here.\n"+
		"Your builds keep their results in the same folder, and removing it removes them.\n"+
		stdUndo+"\n", got, version)
	sayOtherCaches(deps, own)

	return removeOlderStd(deps, version)
}

func sayOtherCaches(deps env, own bazel.OtherCaches) {
	if own.Remote {
		say.Printf(deps.stdout, "Your remote cache stays in use.\n")
	}

	if own.Beaten {
		deps.errlog.Printf(
			"Warning: a build or test line in your home .bazelrc sets a disk cache, " +
				"which wins over this copy. Remove that line to use it.",
		)
	} else if own.Disk {
		say.Printf(deps.stdout, "Note: this replaces the disk cache your bazelrc sets.\n")
	}
}

func stdOff(deps env, project string) error {
	version := bazel.StdVersion(project)

	err := bazel.DropStd(project)
	if err != nil {
		return err //nolint:wrapcheck // worded by bazel
	}

	if version == "" {
		say.Printf(deps.stdout, "This project does not use Rattlery's standard library.\n")

		return nil
	}

	done, err := lockedStd(deps, removeAllStd)
	if err != nil || !done {
		return err
	}

	say.Printf(deps.stdout, "Removed Rattlery's standard library for toolchain %s, "+
		"and every other copy, also for other projects that use them.\n"+cleanOld+
		" Then they prove it on this machine again.\n", version)

	return nil
}

func removeStd(dir string) error {
	err := os.RemoveAll(dir)
	if err != nil {
		return fmt.Errorf("remove %s: %w", dir, err)
	}

	return nil
}

func dropStdOf(project, version string) error {
	if project == "" || bazel.StdVersion(project) != version {
		return nil
	}

	return bazel.DropStd(project) //nolint:wrapcheck // worded by bazel
}

// dispute is why the hub disputes a toolchain version, or "" when it does not or cannot say.
func dispute(ctx context.Context, client *fetch.Client, version string) string {
	doubts, err := client.Doubts(ctx, toolchain.Package, version)
	if err != nil {
		return ""
	}

	for _, doubt := range doubts {
		if reason, found := strings.CutPrefix(doubt, disputed); found {
			return reason
		}
	}

	return ""
}

func gigabytes(size int64) string { return fmt.Sprintf("%.1f GB", float64(size)/gigabyte) }

// offerStd is the line that offers the proved standard library, or "" where there is none to take.
func offerStd(dir string) string {
	root, err := toolchain.DefaultRoot()
	if err != nil {
		return ""
	}

	project, err := core.Workspace(dir)
	if err != nil {
		return ""
	}

	cfg, err := config.Load(dir)
	if err != nil {
		return ""
	}

	version, lib := toolchain.LocalStd(root, cfg.Toolchain)
	if lib == nil || bazel.StdVersion(project) == version {
		return ""
	}

	return fmt.Sprintf("To take Rattlery's ready-made copy of the standard library instead "+
		"(%s to download, needs %s free on disk): rtly toolchain std",
		gigabytes(lib.Size), gigabytes(lib.Size+lib.UnpackedSize))
}

func sayOfferStd(out io.Writer, dir string) {
	if line := offerStd(dir); line != "" {
		say.Printf(out, "%s\n", line)
	}
}

// usesStd tells that the project's rc files give Bazel the proved standard library.
func usesStd(project string) bool {
	version := bazel.StdVersion(project)

	return version != "" && newerToolchain(project, version) == "" &&
		toolchain.MarkedStd(bazel.StdDir(version)) != ""
}

// newerToolchain is the toolchain the project builds with when that is not used, or "".
func newerToolchain(project, used string) string {
	root, err := toolchain.DefaultRoot()
	if err != nil {
		return ""
	}

	cfg, err := config.Load(project)
	if err != nil {
		return ""
	}

	version, _ := toolchain.LocalStd(root, cfg.Toolchain)
	if version == used {
		return ""
	}

	return version
}

// sayStd is doctor's line about the proved standard library. It removes a disputed one.
func sayStd(ctx context.Context, report io.Writer) {
	project := projectHere()
	used := bazel.StdVersion(project)
	versions := dropDisputed(ctx, report, project, stdVersions())

	switch {
	case used == "" || bazel.StdVersion(project) == "":
	case newerToolchain(project, used) != "":
		say.Printf(
			report,
			"WARN  std        this project takes the standard library of toolchain %s "+
				"but builds with %s: run rtly toolchain std, or rtly toolchain std off\n",
			used,
			newerToolchain(project, used),
		)
	case slices.Contains(versions, used) && usesStd(project):
		say.Printf(report, "OK    std        standard library for toolchain %s, "+
			"built and checked by Rattlery on its own builder with Anthropic's compiler. %s\n",
			used, stdUndo)
	default:
		say.Printf(report, "WARN  std        the standard library for toolchain %s is not "+
			"complete here: run rtly toolchain std\n", used)
	}
}

func projectHere() string {
	here, err := os.Getwd()
	if err != nil {
		return ""
	}

	project, err := core.Workspace(here)
	if err != nil {
		return ""
	}

	return project
}

// stdVersions is the toolchain versions whose standard library is on this machine.
func stdVersions() []string {
	parent := bazel.StdDir("")
	if parent == "" {
		return nil
	}

	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil
	}

	var versions []string

	for _, entry := range entries {
		if entry.IsDir() && config.ValidVersion(entry.Name()) {
			versions = append(versions, entry.Name())
		}
	}

	return versions
}

// dropDisputed removes the disputed ones and gives back the rest.
func dropDisputed(
	ctx context.Context, report io.Writer, project string, versions []string,
) []string {
	if len(versions) == 0 {
		return nil
	}

	client, err := fetch.New(hub.New().Base)
	if err != nil {
		return versions
	}

	return slices.DeleteFunc(versions, func(version string) bool {
		reason := dispute(ctx, client, version)
		if reason == "" {
			return false
		}

		said := "removed the standard library"

		err := errors.Join(removeStd(bazel.StdDir(version)), dropStdOf(project, version))
		if err != nil {
			said = "could not remove the standard library: " + err.Error()
		}

		say.Printf(report, "WARN  std        %s for toolchain %s, which is disputed: %s. "+
			cleanOld+"\n", said, version, reason)

		return true
	})
}

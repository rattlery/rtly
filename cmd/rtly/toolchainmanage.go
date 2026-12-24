package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/progress"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

func useToolchain(deps env, opts *toolchain.Options) {
	notes, err := claims.UseToolchain(".", opts.Root, opts.Workspace, opts.Pin)
	if err != nil {
		deps.errlog.Printf("Warning: %v.", err)

		return
	}

	for _, note := range notes {
		if opts.JSON {
			deps.errlog.Println(note + ".")
		} else {
			say.Printf(deps.stdout, "%s.\n", note)
		}
	}
}

// linkToolchain makes the link a fresh clone lacks, from a toolchain already on this machine.
func linkToolchain(ctx context.Context, deps env, args []string) {
	host := thisMachine(ctx)
	if args[0] != cmdInstall && !mayInstall(args) || !claims.Unlinked(".") ||
		toolchain.CheckPlatform(host.goos, host.goarch, host.cpuinfo) != nil {
		return
	}

	root, err := toolchain.DefaultRoot()
	if err != nil {
		return
	}

	pin := pinnedHere(root)

	workspace := workspaceFor(root, pin)
	if workspace == "" {
		say.Printf(deps.stdout, "Next: MODULE.bazel builds with %s, which is not made yet: "+
			"run rtly toolchain install\n", claims.Link)

		return
	}

	notes, err := claims.UseToolchain(".", root, workspace, pin)
	if err != nil {
		deps.errlog.Printf("Warning: %v.", err)

		return
	}

	say.Printf(
		deps.stdout,
		"Linked %s to the installed Rattle toolchain, so bazel builds here.\n",
		claims.Link,
	)

	for _, note := range notes {
		say.Printf(deps.stdout, "%s.\n", note)
	}
}

// workspaceFor is the installed workspace the project takes: its pin's, else the linked one.
func workspaceFor(root, pin string) string {
	linked := claims.OwnRattle()
	if linked == "" {
		var err error

		linked, err = toolchain.Workspace(root)
		if err != nil {
			linked = ""
		}
	}

	if pin == "" || linked != "" && toolchain.VersionOf(root, linked) == pin {
		return linked
	}

	for _, got := range toolchain.List(root) {
		if got.Version != pin {
			continue
		}

		for _, dir := range got.Dirs {
			workspace := filepath.Join(dir, "rattle")

			_, err := os.Stat(filepath.Join(workspace, "MODULE.bazel"))
			if err == nil {
				return workspace
			}
		}
	}

	return ""
}

func overrideNotes(dir string) []string {
	root, err := toolchain.DefaultRoot()
	if err != nil {
		return nil
	}

	if note := claims.Mismatch(dir, root, pinnedHere(root)); note != "" {
		return []string{note}
	}

	return nil
}

// pinnedHere is the toolchain version the project in the current folder pins, or empty.
func pinnedHere(root string) string {
	dir, err := toolchainScope(".", root)
	if err != nil {
		return ""
	}

	cfg, err := config.Load(dir)
	if err != nil {
		return ""
	}

	return cfg.Toolchain
}

// usedHere says how the project in the current folder uses the version, or empty.
func usedHere(root string, got toolchain.Present) string {
	if pinnedHere(root) == got.Version {
		return "rtly.toml here pins it"
	}

	for _, dir := range got.Dirs {
		if claims.Uses(".", dir) {
			return "MODULE.bazel here builds with it"
		}
	}

	return ""
}

func toolchainList(deps env, args []string) error {
	if len(args) != 0 {
		return usageError(toolchainUsage)
	}

	root, err := toolchain.DefaultRoot()
	if err != nil {
		return err //nolint:wrapcheck // worded by toolchain
	}

	found := toolchain.List(root)
	if len(found) == 0 {
		say.Printf(deps.stdout, "No toolchain is installed in %s.\n", root)

		return nil
	}

	for _, got := range found {
		var notes []string
		if got.Linked {
			notes = append(notes, "linked in "+filepath.Join(root, "bin"))
		}

		if how := usedHere(root, got); how != "" {
			notes = append(notes, how)
		}

		line := got.Version + "  " + sizeOf(got.Dirs...)
		if len(notes) > 0 {
			line += "  " + strings.Join(notes, ", ")
		}

		say.Printf(deps.stdout, "%s\n", line)
	}

	return nil
}

func toolchainRemove(deps env, args []string) error {
	if len(args) != 1 {
		return usageError(toolchainUsage)
	}

	root, err := toolchain.DefaultRoot()
	if err != nil {
		return err //nolint:wrapcheck // worded by toolchain
	}

	found := toolchain.List(root)

	index := slices.IndexFunc(
		found,
		func(got toolchain.Present) bool { return got.Version == args[0] },
	)
	if index < 0 {
		have := make([]string, 0, len(found))
		for _, got := range found {
			have = append(have, got.Version)
		}

		return usageError("toolchain " + args[0] + " is not installed. Installed: " +
			shownOr(strings.Join(have, ", "), "none"))
	}

	got := found[index]
	how := usedHere(root, got)
	size := sizeOf(got.Dirs...)

	err = toolchain.Remove(root, got)
	if err != nil {
		return err //nolint:wrapcheck // worded by toolchain
	}

	say.Printf(deps.stdout, "Removed toolchain %s (%s).\n", got.Version, size)

	if how != "" {
		say.Printf(deps.stdout, "This project used it (%s): run rtly toolchain install here "+
			"to get it, or the newest, again.\n", how)
	}

	if got.Linked {
		say.Printf(
			deps.stdout,
			"rattle and antt in %s are no longer linked.\n",
			filepath.Join(root, "bin"),
		)
	}

	return nil
}

func shownOr(text, none string) string {
	if text == "" {
		return none
	}

	return text
}

func sizeOf(dirs ...string) string {
	var total int64

	for _, dir := range dirs {
		_ = filepath.WalkDir( //nolint:errcheck // a size for people
			dir, func(_ string, entry os.DirEntry, err error) error {
				if err == nil && entry.Type().IsRegular() {
					info, infoErr := entry.Info()
					if infoErr == nil {
						total += info.Size()
					}
				}

				return nil
			})
	}

	return progress.Size(total)
}

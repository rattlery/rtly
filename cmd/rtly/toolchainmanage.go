package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/pack"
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

const (
	flagBazelrc = "--bazelrc"
	noFileName  = flagBazelrc + " needs a file name, such as user.bazelrc"
)

func noWorkspace() error {
	if agent.LocalCompiler() {
		return claims.ErrNoOwn
	}

	return toolchain.ErrNoWorkspace
}

// writeBazelrc makes Bazel use the toolchain through file and leaves MODULE.bazel alone.
func writeBazelrc(ctx context.Context, deps env, opts *toolchain.Options, file string) error {
	own := claims.OwnRattle()

	workspace := cmp.Or(own, opts.Workspace)
	if workspace == "" {
		return noWorkspace()
	}

	project, err := projectFolder()
	if err != nil {
		return err
	}

	got, err := bazel.WriteToolchainRC(project, file, workspace)
	if err != nil {
		return fmt.Errorf("--bazelrc: %w", err)
	}

	tell := func(format string, args ...any) {
		if opts.JSON {
			deps.errlog.Printf(format, args...)
		} else {
			say.Printf(deps.stdout, format+"\n", args...)
		}
	}

	lines := "1 line"
	if got.Lines > 1 {
		lines = fmt.Sprintf("%d lines", got.Lines)
	}

	tell("%s", wrote(got, lines, file, own))
	tell("%s", undo(got, file))

	if got.Beaten != "" {
		deps.errlog.Printf("Warning: bazel here would still use another Rattle: the rtly line in "+
			"%s wins. Delete the line there that names rattle and ends in # rtly.", got.Beaten)
	}

	if bazel.IsProject(project) {
		tell("MODULE.bazel was not changed.")
	}

	if got.Outside {
		deps.errlog.Printf("Warning: %s is outside this project, so Bazel projects without Rattle "+
			"that read it then fail.", file)
	}

	warnGit(ctx, deps, file)

	if got.Cache {
		bazel.TrimCache(bazel.CacheDir(), bazel.CacheLimit, time.Now())
	}

	return nil
}

// wrote says what the lines in file give bazel, own being the Rattle in RATTLE_HOME.
func wrote(got bazel.ToolchainRC, lines, file, own string) string {
	used, named := "this toolchain", ""
	if own != "" {
		used = "the Rattle in RATTLE_HOME (" + own + ")"
		named = ", naming " + used
	}

	switch {
	case got.Import != "":
	case got.Beaten != "":
		return fmt.Sprintf("Wrote %s to %s%s.", lines, file, named)
	default:
		return fmt.Sprintf("Wrote %s to %s. bazel here now uses %s.", lines, file, used)
	}

	return fmt.Sprintf("Wrote %s to %s%s. Add this line to .bazelrc, so bazel reads it:\n  %s",
		lines, file, named, got.Import)
}

func undo(got bazel.ToolchainRC, file string) string {
	said := "To undo, delete the lines marked # rtly in " + file
	if got.Import != "" {
		said += " and that line in .bazelrc"
	}

	return said + "."
}

// projectFolder is the Bazel workspace that the current folder is in, or else that folder.
func projectFolder() (string, error) {
	dir, err := filepath.Abs(".")
	if err != nil {
		return "", usageError(err.Error())
	}

	root, err := core.Workspace(dir)
	if err != nil {
		return dir, nil //nolint:nilerr // no Bazel workspace
	}

	return root, nil
}

// warnGit warns when git would carry the machine path in file, where a link leads.
func warnGit(ctx context.Context, deps env, file string) {
	target, err := filepath.EvalSymlinks(file)
	if err != nil {
		target = file
	}

	_, err = pack.Git(
		ctx, filepath.Dir(target), "ls-files", "--error-unmatch", "--", filepath.Base(target),
	)

	switch {
	case err == nil:
		deps.errlog.Printf("Warning: git tracks %s, which holds a path of this machine. "+
			"Run git rm --cached %s and add it to .gitignore.", target, target)
	case unignored(ctx, target):
		deps.errlog.Printf("Warning: git does not ignore %s, which holds a path of this machine. "+
			"Add it to .gitignore.", target)
	default:
	}
}

// unignored tells that file is in a git checkout that does not ignore it.
func unignored(ctx context.Context, file string) bool {
	_, err := pack.Git(
		ctx, filepath.Dir(file), "check-ignore", "-q", "--", filepath.Base(file),
	)

	var exit *exec.ExitError

	return errors.As(err, &exit) && exit.ExitCode() == 1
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
		sayUnlinked(deps)

		return
	}

	notes, err := claims.UseToolchain(".", root, workspace, pin)
	if err != nil {
		deps.errlog.Printf("Warning: %v.", err)

		return
	}

	say.Printf(
		deps.stdout,
		"Linked %s to %s, so bazel builds here.\n",
		claims.Link, linkedTo(),
	)

	for _, note := range notes {
		say.Printf(deps.stdout, "%s.\n", note)
	}
}

func linkedTo() string {
	if agent.LocalCompiler() {
		return "your Rattle build"
	}

	return "the installed Rattle toolchain"
}

// sayUnlinked names the next step, which rtly has none of for the user's own compiler.
func sayUnlinked(deps env) {
	if !agent.LocalCompiler() {
		say.Printf(deps.stdout, "Next: MODULE.bazel builds with %s, which is not made yet: "+
			"run rtly toolchain install\n", claims.Link)
	}
}

// workspaceFor is the installed workspace the project takes: its pin's, else the linked one.
func workspaceFor(root, pin string) string {
	if agent.LocalCompiler() {
		return claims.OwnRattle()
	}

	return ourWorkspace(root, pin)
}

func ourWorkspace(root, pin string) string {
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
		again := "run rtly toolchain install here to get it, or the newest, again"
		if agent.LocalCompiler() {
			again = claims.SetOwn
		}

		say.Printf(deps.stdout, "This project used it (%s): %s.\n", how, again)
	}

	sayPointing(deps, got.Dirs)

	err = removeStdOf(deps, got.Version)
	if err != nil {
		return err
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

// removeStdOf removes a removed toolchain's standard library.
func removeStdOf(deps env, version string) error {
	dir := bazel.StdDir(version)
	if dir == "" || bytesIn(dir) == 0 {
		return nil
	}

	size := sizeOf(dir)

	done, err := lockedStd(deps, func() error {
		var dropped error

		project, found := projectFolder()
		if found == nil {
			dropped = dropStdOf(project, version)
		}

		return errors.Join(dropped, removeStd(dir))
	})
	if err != nil || !done {
		return err
	}

	say.Printf(
		deps.stdout,
		"Removed its standard library (%s), which every project shared.\n",
		size,
	)

	return nil
}

// sayPointing names the rc files that still give Bazel a removed toolchain.
func sayPointing(deps env, dirs []string) {
	project, err := projectFolder()
	if err != nil {
		return
	}

	for _, file := range bazel.PointingAt(project, dirs) {
		file = fromHere(project, file)

		fix := "run rtly toolchain install --bazelrc " + file + " here"
		if agent.LocalCompiler() {
			fix = "delete its lines marked # rtly"
		}

		say.Printf(deps.stdout, "%s still points at it: %s.\n", file, fix)
	}
}

// fromHere names a file of the project so that a command run in the current folder finds it.
func fromHere(project, file string) string {
	rel, err := filepath.Rel(project, file)
	if err != nil || !filepath.IsLocal(rel) {
		return file
	}

	here, err := filepath.Abs(".")
	if err != nil {
		return file
	}

	rel, err = filepath.Rel(here, file)
	if err != nil {
		return file
	}

	return rel
}

// servedByRC gives the rc file that hands this project its Rattle, or empty. With --bazelrc
// named there is none to look for.
func servedByRC(bazelrc string) string {
	project, err := projectFolder()
	if err != nil || bazelrc != "" {
		return ""
	}

	file, _ := bazel.ToolchainFile(project, "")

	return file
}

// sayStaleRC says when file names another Rattle than workspace.
func sayStaleRC(deps env, opts *toolchain.Options, file string) {
	project, err := projectFolder()
	if err != nil {
		return
	}

	_, current := bazel.ToolchainFile(project, cmp.Or(claims.OwnRattle(), opts.Workspace))
	if current {
		return
	}

	file = fromHere(project, file)

	note := fmt.Sprintf("%s makes bazel here use another Rattle: run rtly toolchain install "+
		"--bazelrc %s to change it.", file, file)
	if opts.JSON {
		deps.errlog.Println(note)
	} else {
		say.Printf(deps.stdout, "%s\n", note)
	}
}

func shownOr(text, none string) string {
	if text == "" {
		return none
	}

	return text
}

func sizeOf(dirs ...string) string { return progress.Size(bytesIn(dirs...)) }

func bytesIn(dirs ...string) int64 {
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

	return total
}

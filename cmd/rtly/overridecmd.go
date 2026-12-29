package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/projlock"
	"github.com/rattlery/rtly/internal/say"
)

const (
	cmdOverride = "override"
	flagRemove  = "--remove"
	overrideKey = "overrides"

	overrideArgs = 2
)

var errOtherPackage = errors.New("holds")

func overrideDoc() doc {
	return doc{
		name:    cmdOverride,
		args:    "[<github.com/owner/name> <folder>] | --remove <github.com/owner/name> [--json]",
		need:    "a package and a folder",
		summary: "build a package from a local folder, or list what is overridden",
		examples: []string{
			"rtly override github.com/acme/widgets ../widgets",
			"rtly override",
			"rtly override --remove github.com/acme/widgets",
		},
		exits: []int{0, 1, 2},
		notes: "Bazel then builds the package from the folder. rtly.lock, rtly verify, rtly claims " +
			"and rtly publish stay with the locked version, and say so. On Windows it needs Developer " +
			"Mode, for links. The override is kept in .rtly, which git " +
			"ignores, and .bazelrc gets one try-import line for it. A package that is not in rtly.lock, " +
			"from a folder whose rattlery.json names it, is written into MODULE.bazel instead. After you change the folder's " +
			"MODULE.bazel or add a file at its top, run the command again.\n\n" + jsonNote(),
		hub: false,
	}
}

func overrideCmd(ctx context.Context, deps env, args []string) error {
	here, err := os.Getwd()
	if err != nil {
		return err //nolint:wrapcheck // names the call itself
	}

	dir := bazel.ProjectDir(here)
	if dir != here {
		deps.errlog.Println("Using the project in " + dir)
	}

	switch {
	case len(args) == 0:
		listOverrides(deps, dir)

		return nil
	case len(args) != overrideArgs:
		entry, _ := docFor(cmdOverride)

		return usageError(missingMessage(entry))
	}

	args = removeFirst(args)

	pkg := args[0]
	if pkg == flagRemove {
		pkg = args[1]
	}

	owner, _, bad := manifest.ParseName(pkg)
	if bad != nil || !manifest.HasHost(owner) {
		return usageError(pkg + " is not a full package name, such as github.com/acme/widgets")
	}

	release, err := projlock.Take(ctx, filepath.Join(dir, projectLockPath), "rtly "+cmdOverride,
		func(holder string) { deps.errlog.Println("waiting for " + holder + " in this folder") })
	if err != nil {
		return err //nolint:wrapcheck // worded by projlock
	}

	defer release()

	if args[0] == flagRemove {
		return removeOverride(deps, dir, pkg)
	}

	return setOverride(deps, dir, pkg, args[1])
}

func removeFirst(args []string) []string {
	if args[1] == flagRemove {
		return []string{flagRemove, args[0]}
	}

	return args
}

func setOverride(deps env, dir, pkg, path string) error {
	folder, err := filepath.Abs(path)
	if err != nil {
		return usageError(err.Error())
	}

	info, err := os.Stat(folder)
	if err != nil || !info.IsDir() || strings.ContainsAny(folder, "\r\n") {
		return usageError(path + " is not a folder")
	}

	file, unread := lock.Read(dir)
	if unread != nil {
		file.Packages = nil
	}

	done, err := setSibling(deps, dir, pkg, folder, file)
	if done || err != nil {
		return err
	}

	return setWrapped(deps, dir, pkg, folder, file)
}

// setWrapped keeps the override in .rtly, in place of the version in rtly.lock.
func setWrapped(deps env, dir, pkg, folder string, file lock.File) error {
	err := bazel.SetLocal(dir, pkg, folder, localModule(file, pkg))
	if err != nil {
		return err //nolint:wrapcheck // names the package
	}

	fetch.IgnoreInstalled(dir)

	if bazel.IsProject(dir) {
		_, err = bazel.Ignore(dir, ".rtly")
		if err != nil {
			say.Printf(deps.stdout, "Warning: %v, so add .rtly to %s.\n", err, bazel.IgnoreFile)
		}
	}

	deps.put(overrideKey, localsOf(dir))
	say.Printf(deps.stdout, "%s now builds from %s\n", pkg, folder)
	warnOverride(deps, dir, pkg, folder)

	return nil
}

// A package that rtly.lock does not hold has nothing for .rtly to replace, so MODULE.bazel
// takes it from its source folder, and a publish then states it.
func setSibling(deps env, dir, pkg, folder string, file lock.File) (bool, error) {
	_, locked := file.Find(pkg)
	written := slices.ContainsFunc(bazel.Siblings(dir), func(one bazel.Local) bool {
		return one.Name == pkg
	})

	stated := folderName(folder)
	if !written && (locked || !strings.EqualFold(stated, pkg)) {
		return false, nil
	}

	if written && stated != "" && !strings.EqualFold(stated, pkg) {
		return false, fmt.Errorf(
			"%s %w %s, not %s, so nothing was changed",
			folder,
			errOtherPackage,
			stated,
			pkg,
		)
	}

	module, err := bazel.AddSibling(dir, pkg, folder)
	if module == "" || err != nil {
		return false, err //nolint:wrapcheck // names the file
	}

	_, err = bazel.RemoveLocal(dir, pkg)
	if err != nil {
		return false, err //nolint:wrapcheck // names the file
	}

	deps.put(overrideKey, localsOf(dir))
	say.Printf(deps.stdout, "%s now builds from %s\n"+
		"MODULE.bazel now takes it from there. Name it in a BUILD file as @%s//:<target>.\n",
		pkg, folder, module)

	return true, nil
}

// A published archive has no MODULE.bazel: it gets the one rtly install writes.
func localModule(file lock.File, pkg string) []byte {
	row, locked := file.Find(pkg)
	if !locked {
		row.Name = pkg
	}

	return pinnedModule(&row, file.Packages, nil, &bazel.Module{
		Repo: "", Deps: nil, Overrides: nil, Extends: false,
	})
}

func renewOverrides(deps env) {
	if len(bazel.Locals(".")) == 0 {
		return
	}

	file, err := lock.Read(".")
	if err != nil {
		return
	}

	err = bazel.SyncLocals(".", func(pkg string) []byte { return localModule(file, pkg) })
	if err != nil {
		say.Printf(deps.stdout, "Warning: %v. Run rtly override again.\n", err)
	}
}

func warnOverride(deps env, dir, pkg, folder string) {
	inside, outside := filepath.Rel(folder, dir)
	if outside == nil && filepath.IsLocal(inside) {
		say.Printf(
			deps.stdout,
			"Warning: %s holds this project, so Bazel may loop through its links.\n",
			folder,
		)
	}

	file, err := lock.Read(dir)
	if _, locked := file.Find(pkg); err != nil {
		say.Printf(deps.stdout, "Warning: %v, so the module name is a guess. Fix rtly.lock and "+
			"run rtly fetch.\n", fetch.LockProblem(err))
	} else if !locked {
		say.Printf(
			deps.stdout,
			"Warning: %s is not in rtly.lock, so Bazel stops on this override. "+
				"For a package not on the hub yet, %s needs a rattlery.json with that name and a "+
				"MODULE.bazel with module(): add them and run this again. If it is on the hub, run "+
				"rtly add %s. To undo, run rtly override --remove %s.\n",
			pkg,
			folder,
			pkg,
			pkg,
		)
	}

	if other := otherThan(pkg, folder); other != "" {
		say.Printf(deps.stdout, "Warning: %s %s.\n", folder, other)
	}

	if !bazel.IsProject(dir) {
		say.Printf(deps.stdout, "Warning: no MODULE.bazel here, so no build uses it yet.\n")
	}
}

// otherThan says why folder does not look like the source of pkg, or gives nothing.
func otherThan(pkg, folder string) string {
	if stated := folderName(folder); stated != "" {
		if strings.EqualFold(stated, pkg) {
			return ""
		}

		return "holds " + stated + ", not " + pkg
	}

	module := bazel.ModuleStated(bazel.WholeModule(folder))

	switch {
	case module != "" && !namesPackage(module, pkg):
		return "holds the module " + module + ", which does not look like " + pkg
	case module == "" && !bazel.IsProject(folder) && len(bazel.BuildFiles(folder)) == 0:
		return "holds no MODULE.bazel, rattlery.json or BUILD file, so there is nothing to build"
	default:
		return ""
	}
}

// folderName is the full name the rattlery.json of folder states, or empty.
func folderName(folder string) string {
	var stated struct {
		Name string `json:"name"`
	}

	raw, err := pack.ReadManifest(folder)
	if err != nil || json.Unmarshal(raw, &stated) != nil || stated.Name == "" {
		return ""
	}

	return lock.Moved(stated.Name)
}

func namesPackage(module, pkg string) bool {
	_, name := lock.SplitName(pkg)
	plain := func(text string) string { return strings.ReplaceAll(text, "-", "_") }

	return module == bazel.ModuleName(pkg) || strings.EqualFold(plain(module), plain(name))
}

func removeOverride(deps env, dir, pkg string) error {
	had, err := bazel.RemoveLocal(dir, pkg)
	if err != nil {
		return err //nolint:wrapcheck // names the file
	}

	module, sibling, err := bazel.RemoveSibling(dir, pkg)
	if err != nil {
		return err //nolint:wrapcheck // names the file
	}

	deps.put(overrideKey, localsOf(dir))

	switch {
	case sibling:
		say.Printf(deps.stdout, "Took the override of %s out of MODULE.bazel.\n", pkg)

		if len(bazel.Uses(dir, module)) > 0 {
			say.Printf(
				deps.stdout,
				"Your BUILD files still name @%s: take those lines out.\n",
				module,
			)
		}
	case had:
		say.Printf(deps.stdout, "%s builds from the version in rtly.lock again.\n", pkg)
	default:
		say.Printf(deps.stdout, "%s has no override.\n", pkg)
	}

	return nil
}

func dropOverrides(deps env, names []string) error {
	file, err := readLock()
	if err != nil {
		return err
	}

	for _, name := range names {
		if _, kept := file.Find(name); kept {
			continue
		}

		had, err := bazel.RemoveLocal(".", name)
		if err != nil {
			return err //nolint:wrapcheck // names the file
		}

		if had {
			say.Printf(deps.stdout, "Took back the override of %s.\n", name)
		}
	}

	return nil
}

func localsOf(dir string) []bazel.Local {
	return append(append([]bazel.Local{}, bazel.Locals(dir)...), bazel.Siblings(dir)...)
}

func listOverrides(deps env, dir string) {
	all := localsOf(dir)
	deps.put(overrideKey, all)

	if deps.replying() {
		return
	}

	if len(all) == 0 {
		say.Printf(deps.stdout, "No overrides.\n")

		return
	}

	table := [][]string{{"Name", "Folder"}}

	for _, one := range all {
		folder := one.Folder
		if one.Missing {
			folder += " (missing)"
		}

		table = append(table, []string{one.Name, folder})
	}

	say.Printf(deps.stdout, "%s", columns(table))
	sayStale(deps.stdout, all)
}

const overrideUnused = "Warning: your build takes %s from a local folder, but this command uses " +
	"the version in rtly.lock.\n"

func overridesAt(dir string) (string, []bazel.Local) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir, nil
	}

	root, err := core.Workspace(abs)
	if err != nil {
		root = abs
	}

	return root, bazel.Locals(root)
}

// sayIgnoredOverrides is for a command that sets up each override again once it has run.
func sayIgnoredOverrides(out io.Writer, dir string) {
	_, all := overridesAt(dir)

	names := make([]string, 0, len(all))
	for _, one := range all {
		names = append(names, one.Name)
	}

	if len(names) > 0 {
		say.Printf(out, overrideUnused, strings.Join(names, ", "))
	}
}

func sayOverrideState(out io.Writer, dir string) {
	root, all := overridesAt(dir)
	sayOverrides(out, all)
	sayMissing(out, bazel.Siblings(root))
}

func sayMissing(out io.Writer, all []bazel.Local) {
	for _, one := range all {
		if one.Missing {
			say.Printf(out, "Warning: the override folder %s of %s is missing: put it back or "+
				"run rtly override --remove %s.\n", one.Folder, one.Name, one.Name)
		}
	}
}

// overrideFolders has the folder that Bazel takes each overridden package from.
func overrideFolders(dir string) map[string]string {
	_, all := overridesAt(dir)
	out := map[string]string{}

	for _, one := range all {
		switch {
		case one.Missing:
			out[one.Name] = one.Folder + " (missing)"
		case !one.Stale:
			out[one.Name] = one.Folder
		default:
		}
	}

	return out
}

func sayPackageOverrides(out io.Writer, dir string) {
	root, all := overridesAt(dir)
	if len(all) == 0 {
		return
	}

	needs := pack.DepNames(dir)
	under := map[string]bool{}

	got, err := graph.Load(root)
	if err == nil {
		under = got.Under(needs...)
	}

	sayOverrides(out, slices.DeleteFunc(all, func(one bazel.Local) bool {
		return !under[one.Name] && !slices.Contains(needs, one.Name)
	}))
}

func sayOverrides(out io.Writer, all []bazel.Local) {
	var used []string

	for _, one := range all {
		if !one.Stale && !one.Missing {
			used = append(used, one.Name)
		}
	}

	if len(used) > 0 {
		say.Printf(out, overrideUnused, strings.Join(used, ", "))
	}

	sayMissing(out, all)
	sayStale(out, all)
}

func sayStale(out io.Writer, all []bazel.Local) {
	for _, one := range all {
		if !one.Stale {
			continue
		}

		folder := one.Folder
		if strings.Contains(folder, " ") {
			folder = `"` + folder + `"`
		}

		say.Printf(
			out,
			"Warning: the override of %s no longer matches its module name in rtly.lock, "+
				"so your Bazel build may not use the folder. Run rtly override %s %s.\n",
			one.Name,
			one.Name,
			folder,
		)
	}
}

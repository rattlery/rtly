package bazel

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/starlark"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	toolDir     = ".rtly"
	localDir    = ".rtly/override"
	localRC     = ".rtly/override.bazelrc"
	localImport = "try-import %workspace%/" + localRC
	localMark   = "# "
	localFlag   = "common --override_module="
)

// Bazel's own rule for a module name, so that none can hold a path.
var moduleNameRE = regexp.MustCompile(`^[a-z]([a-z0-9._-]*[a-z0-9])?$`)

var errModuleName = errors.New("not a module name Bazel takes")

// Local is a package that Bazel builds from a folder on this machine.
type Local struct {
	Name    string `json:"name"`
	Folder  string `json:"folder"`
	module  string
	Missing bool `json:"missing,omitempty"`
	Stale   bool `json:"stale,omitempty"`
}

// Locals lists the overrides of the project in dir.
func Locals(dir string) []Local {
	out := Listed(dir)
	for i := range out {
		_, err := os.Stat(out[i].Folder)
		out[i].Missing = err != nil
	}

	return out
}

// Listed is Locals without a look at the folders. The project's files name them, and on Windows a
// look at a \\\\host\\share folder signs in to that host.
func Listed(dir string) []Local {
	raw, err := os.ReadFile(filepath.Join(dir, localRC)) //nolint:gosec // the project folder
	if err != nil {
		return nil
	}

	var out []Local

	for line := range strings.SplitSeq(string(raw), "\n") {
		if flag, found := strings.CutPrefix(line, localFlag); found && len(out) > 0 {
			out[len(out)-1].module, _, _ = strings.Cut(flag, "=")

			continue
		}

		rest, marked := strings.CutPrefix(line, localMark)
		if name, folder, found := strings.Cut(rest, " "); marked && found {
			out = append(out, Local{
				Name: name, Folder: folder, Missing: false, module: "", Stale: false,
			})
		}
	}

	// The project's author writes this file, and a module name in it becomes a path.
	out = slices.DeleteFunc(out, func(one Local) bool {
		return !moduleNameRE.MatchString(one.module)
	})

	for i := range out {
		out[i].Stale = out[i].module != moduleOf(dir, out[i].Name)
	}

	return out
}

// SetLocal makes Bazel build pkg from folder. Bazel takes a folder only under the module name
// the project asks for, so it is given one that links to folder's files and renames its module.
// fallback is the MODULE.bazel of a folder that has none.
func SetLocal(dir, pkg, folder string, fallback []byte) error {
	module := moduleOf(dir, pkg)
	if !moduleNameRE.MatchString(module) {
		return fmt.Errorf("override %s: %q is %w", pkg, module, errModuleName)
	}

	err := linkedFolder(dir)
	if err != nil {
		return fmt.Errorf("override %s: %w", pkg, err)
	}

	// Every write and delete goes through root, so no link leads it out of the project.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("override %s: %w", pkg, err)
	}

	defer func() { _ = root.Close() }() //nolint:errcheck // nothing is buffered

	into := filepath.Join(localDir, module)
	next := into + ".new"

	err = wrap(root, next, folder, renamed(sourceModule(folder, fallback), module))
	if err == nil {
		err = importLocals(dir)
	}

	if err == nil {
		err = errors.Join(root.RemoveAll(into), root.Rename(next, into))
	}

	if err != nil {
		return fmt.Errorf("override %s: %w", pkg, errors.Join(err, root.RemoveAll(next)))
	}

	all := Locals(dir)

	index := slices.IndexFunc(all, func(one Local) bool { return one.Name == pkg })
	if index >= 0 {
		if old := all[index].module; old != module {
			err = root.RemoveAll(filepath.Join(localDir, old))
			if err != nil {
				return fmt.Errorf("override %s: %w", pkg, err)
			}
		}

		all = slices.Delete(all, index, index+1)
	}

	return writeLocals(
		root,
		append(all, Local{Name: pkg, Folder: folder, Missing: false, module: module, Stale: false}),
	)
}

func linkedFolder(dir string) error {
	for _, name := range []string{toolDir, localDir} {
		if _, left := pkgdir.Outside(dir, name); left {
			return fmt.Errorf("%s %w: remove the link and run this again", name, errLinkedFile)
		}
	}

	return nil
}

func SyncLocals(dir string, fallback func(pkg string) []byte) error {
	all := Locals(dir)
	if len(all) == 0 {
		return nil
	}

	var failed []error

	for _, one := range all {
		module := moduleOf(dir, one.Name)
		if one.module == module && one.Missing {
			continue
		}

		wrapped := filepath.Join(dir, localDir, module, moduleFile)
		have, err := os.ReadFile(wrapped) //nolint:gosec // rtly's own
		text := renamed(sourceModule(one.Folder, fallback(one.Name)), module)

		if err != nil || one.module != module || string(have) != text {
			failed = append(failed, SetLocal(dir, one.Name, one.Folder, fallback(one.Name)))
		}
	}

	return errors.Join(append(failed, importLocals(dir))...)
}

func sourceModule(folder string, fallback []byte) string {
	if text := moduleText(folder); text != "" {
		return text
	}

	return string(fallback)
}

func importLocals(dir string) error {
	if !IsProject(dir) {
		return nil
	}

	raw, err := os.ReadFile(filepath.Join(dir, rcFile)) //nolint:gosec // the project folder
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", rcFile, err)
	}

	for line := range strings.SplitSeq(string(raw), "\n") {
		if strings.TrimSpace(line) == localImport {
			return nil
		}
	}

	return appendLines(filepath.Join(dir, rcFile), []string{localImport})
}

// RemoveLocal takes the override of pkg away, and says whether there was one.
func RemoveLocal(dir, pkg string) (bool, error) {
	all := Locals(dir)

	index := slices.IndexFunc(all, func(one Local) bool { return one.Name == pkg })
	if index < 0 {
		return false, nil
	}

	gone := localDir
	if len(all) > 1 {
		gone = filepath.Join(localDir, all[index].module)
	}

	left := slices.Delete(all, index, index+1)

	root, err := os.OpenRoot(dir)
	if err != nil {
		return false, fmt.Errorf("remove the override of %s: %w", pkg, err)
	}

	defer func() { _ = root.Close() }() //nolint:errcheck // nothing is buffered

	err = root.RemoveAll(gone)
	if err != nil {
		return false, fmt.Errorf("remove the override of %s: %w", pkg, err)
	}

	err = writeLocals(root, left)
	if err != nil || len(left) > 0 {
		return true, err
	}

	return true, dropLines(filepath.Join(dir, rcFile), []string{localImport})
}

func writeLocals(root *os.Root, all []Local) error {
	if len(all) == 0 {
		err := root.Remove(localRC)
		if err != nil {
			return fmt.Errorf("remove %s: %w", localRC, err)
		}

		return nil
	}

	var text strings.Builder

	for _, one := range all {
		fmt.Fprintf(&text, "%s%s %s\n%s%s=%%workspace%%/%s/%s\n",
			localMark, one.Name, one.Folder, localFlag, one.module, localDir, one.module)
	}

	err := replaceIn(root, localRC, []byte(text.String()))
	if err != nil {
		return fmt.Errorf("write %s: %w", localRC, err)
	}

	return nil
}

// replaceIn puts a new file at name, and so replaces a link there instead of following it.
func replaceIn(root *os.Root, name string, data []byte) error {
	next := name + ".new"

	err := root.RemoveAll(next)
	if err == nil {
		err = root.WriteFile(next, data, filePerm)
	}

	if err != nil {
		return fmt.Errorf("write beside: %w", err)
	}

	return swap.Retry(func() error { //nolint:wrapcheck // worded by the caller
		return root.Rename(next, name)
	})
}

func wrap(root *os.Root, into, folder, text string) error {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return fmt.Errorf("read the folder: %w", err)
	}

	err = errors.Join(root.RemoveAll(into), root.MkdirAll(into, swap.DirPerm))
	if err != nil {
		return fmt.Errorf("make %s: %w", into, err)
	}

	for _, entry := range entries {
		name := entry.Name()
		if leftOut(entry) {
			continue
		}

		// Root.Symlink makes a file link on Windows for a folder outside the root, so the
		// link is made by path, in the folder that root has just made.
		err = os.Symlink(filepath.Join(folder, name), filepath.Join(root.Name(), into, name))
		if err != nil {
			return linkFailed(name, err)
		}
	}

	err = root.WriteFile(filepath.Join(into, moduleFile), []byte(text), filePerm)
	if err != nil {
		return fmt.Errorf("write %s: %w", moduleFile, err)
	}

	return nil
}

// Windows gives this to a user without the right to make links.
const errNoLinkRight = syscall.Errno(1314)

func linkFailed(name string, err error) error {
	if errors.Is(err, errNoLinkRight) {
		return fmt.Errorf("link %s: turn on Developer Mode in Windows Settings, "+
			"then run this again: %w", name, err)
	}

	return fmt.Errorf("link %s: %w", name, err)
}

func leftOut(entry os.DirEntry) bool {
	name := entry.Name()
	// Bazel's convenience links are junctions on Windows, so neither a file nor a folder.
	link := strings.HasPrefix(name, "bazel-") && !entry.IsDir() && !entry.Type().IsRegular()

	return link || name == moduleFile || name == moduleFile+".lock" || name == ".rtly" ||
		name == ".git"
}

// renamed gives text's module the name module, and keeps its old name for its own labels.
func renamed(text, module string) string {
	call, err := starlark.ModuleCall(text)
	if err != nil {
		return text
	}

	if call.Open < 0 {
		return "module(name = " + strconv.Quote(module) + ")\n" + text
	}

	name, err := starlark.ModuleArg(text, "name")

	switch {
	case err != nil || name.Text == module:
		return text
	case name.Start == 0:
		return text[:call.Open] + "name = " + strconv.Quote(module) + ", " + text[call.Open:]
	}

	// The closing quote stays where it was.
	after := name.End + 1
	out := text[:name.Start] + module + text[name.End:after]

	repo, err := starlark.ModuleArg(text, "repo_name")
	if err != nil || repo.Start != 0 || name.Text == "" {
		return out + text[after:]
	}

	old := ", repo_name = " + strconv.Quote(name.Text)

	// The name may be the last argument, and then it has just changed length.
	if call.Last <= after {
		return out + old + text[after:]
	}

	return out + text[after:call.Last] + old + text[call.Last:]
}

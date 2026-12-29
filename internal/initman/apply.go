package initman

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

var errPlan = errors.New("nothing was written")

// Changes are the files a move creates and adds to, slash separated below Root.
type Changes struct{ Created, Changed []string }

// Files lists what the plan writes.
func (t *Takeover) Files() Changes {
	var out Changes

	for _, pkg := range t.Packages {
		for _, one := range pkg.Writes {
			if one.Append {
				out.Changed = append(out.Changed, one.Path)
			} else {
				out.Created = append(out.Created, one.Path)
			}
		}
	}

	return out
}

// Unignore adds an exception to each folder's .gitignore for the new files among ignored.
func (t *Takeover) Unignore(ignored []string) error {
	root, err := os.OpenRoot(t.Root)
	if err != nil {
		return fmt.Errorf("open %s: %w", t.Root, err)
	}
	defer root.Close() //nolint:errcheck // each file is closed with its error read

	for _, pkg := range t.Packages {
		file := path.Join(pkg.Dir, gitignore)
		body := exceptions(pkg, ignored)
		info, lstatErr := root.Lstat(filepath.FromSlash(file))

		if body == "" || lstatErr != nil || !info.Mode().IsRegular() {
			continue
		}

		one := Planned{Path: file, Body: "\n" + body, Append: true}

		_, err = put(root, one)
		if err != nil {
			return fmt.Errorf("write %s: %w", Shown(file), err)
		}

		if !slices.ContainsFunc(pkg.Writes, func(had Planned) bool { return had.Path == file }) {
			pkg.Writes = append(pkg.Writes, one)
		}
	}

	return nil
}

// exceptions leaves out a name that a .gitignore pattern would read as more than itself.
func exceptions(pkg *Package, ignored []string) string {
	out := []string{}

	for _, one := range pkg.Writes {
		name := strings.TrimPrefix(one.Path, pkg.Dir+"/")
		if !one.Append && slices.Contains(ignored, one.Path) &&
			!strings.ContainsAny(name, "*?[\\\r\n") {
			out = append(out, "!/"+name+"\n")
		}
	}

	return strings.Join(out, "")
}

// Apply writes the whole plan or nothing. No link takes a write out of the root, no file is
// replaced, and each MODULE.bazel comes last, so that a run that was killed is finished by the next.
func (t *Takeover) Apply() error {
	root, err := os.OpenRoot(t.Root)
	if err != nil {
		return fmt.Errorf("open %s: %w", t.Root, err)
	}
	defer root.Close() //nolint:errcheck // each file is closed with its error read

	var plan []Planned

	for _, pkg := range t.Packages {
		plan = append(plan, pkg.Writes...)
	}

	err = checkPlan(root, plan)
	if err != nil {
		return err
	}

	slices.SortStableFunc(plan, func(a, b Planned) int { return last(a) - last(b) })

	var undo []func() error

	for _, one := range plan {
		back, writeErr := put(root, one)
		if back != nil {
			undo = append(undo, back)
		}

		if writeErr != nil {
			for _, step := range slices.Backward(undo) {
				writeErr = errors.Join(writeErr, step())
			}

			return fmt.Errorf("write %s, so nothing was kept: %w", Shown(one.Path), writeErr)
		}
	}

	return nil
}

func last(one Planned) int {
	if path.Base(one.Path) == moduleName {
		return 1
	}

	return 0
}

// checkPlan reads the plan against the disk before the first write.
func checkPlan(root *os.Root, plan []Planned) error {
	seen := map[string]bool{}

	for _, one := range plan {
		key := strings.ToLower(one.Path)
		info, err := root.Lstat(filepath.FromSlash(one.Path))

		switch {
		case seen[key]:
			return fmt.Errorf("%w: %s is planned twice", errPlan, Shown(one.Path))
		case one.Append && (err != nil || !info.Mode().IsRegular()):
			return fmt.Errorf("%w: %s is not a plain file", errPlan, Shown(one.Path))
		case !one.Append && !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("%w: %s cannot be created, something is there", errPlan,
				Shown(one.Path))
		default:
		}

		seen[key] = true
	}

	return nil
}

// put writes one file and gives what takes it back.
func put(root *os.Root, one Planned) (func() error, error) {
	name := filepath.FromSlash(one.Path)
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	back := func() error { return root.Remove(name) }

	if one.Append {
		flags = os.O_WRONLY | os.O_APPEND

		before, err := root.ReadFile(name)
		if err != nil {
			return nil, err //nolint:wrapcheck // Apply names the file
		}

		back = func() error { return root.WriteFile(name, before, fileMode) }
	}

	file, err := root.OpenFile(name, flags, fileMode)
	if err != nil {
		return nil, err //nolint:wrapcheck // Apply names the file
	}

	_, err = file.WriteString(one.Body)

	return back, errors.Join(err, file.Close())
}

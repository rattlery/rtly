// Package pkgdir guards .rtly/pkgs, so that no write or delete there follows a link out of it.
package pkgdir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const dirPerm = 0o755

// Linked reports whether path is a symbolic link or a Windows junction.
func Linked(path string) bool {
	info, err := os.Lstat(path)

	return err == nil && info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

const maxLinks = 40

// Outside gives where a write to name below dir lands, when a link takes it out of dir.
func Outside(dir, name string) (string, bool) {
	root, rootErr := filepath.Abs(dir)
	full, fullErr := filepath.Abs(filepath.Join(dir, name))

	if rootErr != nil || fullErr != nil {
		return "", false
	}

	target := follow(full, 0)

	rel, err := filepath.Rel(follow(root, 0), target)

	return target, err != nil || !filepath.IsLocal(rel)
}

// follow resolves every link and junction on the way, also one that points at nothing yet.
func follow(path string, depth int) string {
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}

	here := filepath.Join(follow(parent, depth), filepath.Base(path))

	target, err := os.Readlink(here)
	if err != nil || depth >= maxLinks {
		return here
	}

	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(here), target)
	}

	return follow(target, depth+1)
}

// Unlink replaces every link on the way to pkgs/<parts> by a real folder, and never follows it.
func Unlink(dir string, parts ...string) error {
	err := makeTarget(filepath.Join(dir, ".rtly", "pkgs"))
	if err != nil {
		return err
	}

	root, err := open(dir)
	if root == nil {
		return err
	}

	defer func() { _ = root.Close() }() //nolint:errcheck // only read through

	return unlinkAlong(root, parts)
}

// makeTarget creates the folder a link at pkgs points to, when it is not there yet.
func makeTarget(pkgs string) error {
	if !Linked(pkgs) {
		return nil
	}

	err := os.MkdirAll(follow(pkgs, 0), dirPerm) //nolint:gosec // as readable as the other packages
	if err != nil {
		return fmt.Errorf("create the target of .rtly/pkgs: %w", err)
	}

	return nil
}

// Remove deletes pkgs/<parts>, confined to the .rtly folder.
func Remove(dir string, parts ...string) error {
	root, err := open(dir)
	if root == nil {
		return err
	}

	defer func() { _ = root.Close() }() //nolint:errcheck // only read through

	err = unlinkAlong(root, parts)
	if err != nil {
		return err
	}

	err = root.RemoveAll(filepath.Join(parts...))
	if err != nil {
		return fmt.Errorf("remove package files: %w", err)
	}

	return nil
}

// open follows a link at .rtly or .rtly/pkgs and gives no root and no error when neither is there.
func open(dir string) (*os.Root, error) {
	root, err := os.OpenRoot(filepath.Join(dir, ".rtly", "pkgs"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // nothing is installed
	}

	if err != nil {
		return nil, fmt.Errorf("open .rtly/pkgs: %w", err)
	}

	return root, nil
}

func unlinkAlong(root *os.Root, parts []string) error {
	path := ""
	// An owner with a host is several folders, and each of them may be a link.
	parts = strings.Split(strings.Join(parts, "/"), "/")

	for _, part := range parts {
		path = filepath.Join(path, part)

		info, err := root.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		if err != nil {
			return fmt.Errorf("check %s: %w", path, err)
		}

		if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
			continue
		}

		err = root.Remove(path)
		if err == nil {
			err = root.Mkdir(path, dirPerm)
		}

		if err != nil {
			return fmt.Errorf("replace the link %s: %w", path, err)
		}
	}

	return nil
}

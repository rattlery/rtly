package lsp

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	megabyte  = 1 << 20
	mostFiles = 5000
	mostBytes = 32 * megabyte
	staleCopy = time.Hour
	ownFolder = 0o700
	ownFile   = 0o600
	keyBytes  = 8
)

var errNoCopy = errors.New("the private copy could not be made, and the rtly log says why")

var errTooBig = fmt.Errorf(
	"the project holds more than %d files or %d MB, which is too big to copy for unsaved text",
	mostFiles, mostBytes/megabyte,
)

// claim makes the folder that holds the copy of root. Its name stays the same from run to run,
// since Bazel keeps what it built under the path of the workspace.
func claim(parent, root string) (string, error) {
	sum := sha256.Sum256([]byte(root))
	dir := filepath.Join(parent, hex.EncodeToString(sum[:keyBytes]))

	err := os.MkdirAll(parent, ownFolder)
	if err != nil {
		return "", fmt.Errorf("make the folder for the copy: %w", err)
	}

	info, err := os.Lstat(dir) //nolint:gosec // a hashed name in our own cache folder
	if err == nil && time.Since(info.ModTime()) > staleCopy {
		_ = os.RemoveAll(dir) //nolint:errcheck,gosec // our own folder, Mkdir fails if it stayed
	}

	err = os.Mkdir(dir, ownFolder) //nolint:gosec // our own folder
	if errors.Is(err, fs.ErrExist) {
		dir += "-" + strconv.Itoa(os.Getpid())
		err = os.Mkdir(dir, ownFolder) //nolint:gosec // our own folder
	}

	if err != nil {
		return "", fmt.Errorf("make the folder for the copy: %w", err)
	}

	return dir, nil
}

// copying is one walk of a project into its copy.
type copying struct {
	into    *os.Root
	unsaved map[string]string
	root    string
	files   int
	size    int64
}

// privateCopy copies the files of root into dir and lays the unsaved text over them. Linked
// folders and .rtly are linked, not copied. Nothing is written below root.
func privateCopy(root, dir string, unsaved map[string]string) error {
	into, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("open the copy: %w", err)
	}

	defer func() { _ = into.Close() }() //nolint:errcheck // nothing was written through it

	walk := &copying{into: into, unsaved: unsaved, root: root, files: 0, size: 0}

	err = filepath.WalkDir(root, walk.entry) //nolint:gosec // the project folder
	if err != nil {
		return err //nolint:wrapcheck // the walk's own errors say what failed
	}

	for name, text := range unsaved {
		// A file below a linked folder is refused here, and stays as it is on disk.
		path := filepath.FromSlash(name)
		_ = into.WriteFile(path, []byte(text), ownFile) //nolint:errcheck // see above
	}

	return nil
}

func (c *copying) entry(file string, entry fs.DirEntry, err error) error {
	if err != nil || file == c.root {
		return err
	}

	name, err := filepath.Rel(c.root, file)
	if err != nil {
		return fmt.Errorf("copy the project: %w", err)
	}

	link := entry.Type()&fs.ModeSymlink != 0
	info, err := os.Stat(file)

	switch {
	case err != nil || link && strings.HasPrefix(name, "bazel-"):
		return nil //nolint:nilerr // a dead link, or one into Bazel's own trees
	case info.IsDir():
		return c.folder(file, name, entry)
	default:
		return c.file(file, name, info)
	}
}

func (c *copying) folder(file, name string, entry fs.DirEntry) error {
	link := entry.Type()&fs.ModeSymlink != 0

	switch {
	case link || name == ".rtly":
		err := c.into.Symlink(file, name)
		if err != nil {
			return fmt.Errorf("link into the copy: %w", err)
		}

		if link {
			return nil
		}

		return fs.SkipDir
	case strings.HasPrefix(filepath.Base(name), ".git"):
		return fs.SkipDir
	default:
		err := c.into.Mkdir(name, ownFolder)
		if err != nil {
			return fmt.Errorf("copy the project: %w", err)
		}

		return nil
	}
}

func (c *copying) file(file, name string, info fs.FileInfo) error {
	if !info.Mode().IsRegular() || c.unsaved[filepath.ToSlash(name)] != "" {
		return nil
	}

	c.files, c.size = c.files+1, c.size+info.Size()
	if c.files > mostFiles || c.size > mostBytes {
		return errTooBig
	}

	text, err := os.ReadFile(file) //nolint:gosec // a file of the trusted project
	if err != nil {
		return fmt.Errorf("copy the project: %w", err)
	}

	err = c.into.WriteFile(name, text, info.Mode().Perm()|ownFile)
	if err != nil {
		return fmt.Errorf("copy the project: %w", err)
	}

	return nil
}

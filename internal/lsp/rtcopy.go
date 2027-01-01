package lsp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/projlock"
)

const (
	megabyte    = 1 << 20
	mostFiles   = 5000
	mostBytes   = 32 * megabyte
	ownFolder   = 0o700
	ownFile     = 0o600
	keyBytes    = 8
	lockCommand = "rtly lsp"
)

var errNoCopy = errors.New("the private copy could not be made, and the rtly log says why")

var errTooBig = fmt.Errorf(
	"the project holds more than %d files or %d MB, which is too big to copy for unsaved text",
	mostFiles, mostBytes/megabyte,
)

// projectCopy is the copy of one project, which stays while the server runs so that only what changed
// is written again.
type projectCopy struct {
	files   map[string]stamp
	release func()
	dir     string
}

// stamp says what a name of the copy was written from.
type stamp struct {
	at   time.Time
	size int64
	mode fs.FileMode
	sum  [sha256.Size]byte
}

var copyLock = regexp.MustCompile(`^([0-9a-f]{16}(-\d+)?)\.lock$`)

// claim takes the folder that holds the copy of root, and holds it until release. Its name stays
// the same from run to run, since Bazel keeps what it built under the path of the workspace.
func claim(parent, root string) (*projectCopy, error) {
	sum := sha256.Sum256([]byte(root))
	first := hex.EncodeToString(sum[:keyBytes])

	err := os.MkdirAll(parent, ownFolder)
	if err != nil {
		return nil, fmt.Errorf("make the folder for the copy: %w", err)
	}

	// The second name is for a project another rtly has open.
	for _, name := range []string{first, first + "-" + strconv.Itoa(os.Getpid())} {
		release, held := projlock.Hold(filepath.Join(parent, name+".lock"), lockCommand)
		if !held {
			continue
		}

		dir := filepath.Join(parent, name)

		err = os.RemoveAll(dir) //nolint:gosec // rtly's own cache folder
		if err == nil {
			err = os.Mkdir(dir, ownFolder) //nolint:gosec // rtly's own cache folder
		}

		if err != nil {
			release()

			return nil, fmt.Errorf("make the folder for the copy: %w", err)
		}

		return &projectCopy{dir: dir, release: release, files: map[string]stamp{}}, nil
	}

	return nil, errNoCopy
}

// sweep removes the copies that no running rtly holds, of every project. A lock file beside a
// folder says that rtly made it.
func (l *live) sweep(context.Context) {
	parent, err := l.parent()
	if err != nil {
		return
	}

	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}

	for _, entry := range entries {
		found := copyLock.FindStringSubmatch(entry.Name())
		if found == nil || !entry.Type().IsRegular() {
			continue
		}

		release, held := projlock.Hold(filepath.Join(parent, entry.Name()), lockCommand)
		if !held {
			continue
		}

		_ = os.RemoveAll(filepath.Join(parent, found[1])) //nolint:errcheck // the next start tries

		release()
	}
}

// close removes the copies, once no run is left.
func (l *live) close() {
	for root := range l.copies {
		l.discard(root)
	}
}

func (l *live) discard(root string) {
	if one := l.copies[root]; one != nil {
		_ = os.RemoveAll(one.dir) //nolint:errcheck // the next start sweeps it
		one.release()
		delete(l.copies, root)
	}
}

// copyOf is the folder that holds the copy of root.
func (l *live) copyOf(root string) (*projectCopy, error) {
	if one := l.copies[root]; one != nil {
		_, err := os.Lstat(one.dir)
		if err == nil {
			return one, nil
		}

		l.discard(root)
	}

	parent, err := l.parent()
	if err != nil {
		return nil, fmt.Errorf("find a folder for the copy: %w", err)
	}

	one, err := claim(parent, root)
	if err != nil {
		return nil, err
	}

	l.copies[root] = one

	return one, nil
}

// private copies root with the editor's text. done takes the editor's text out of the copy.
func (l *live) private(ctx context.Context, root string) (copied, func(), error) {
	none := func() {}

	one, err := l.copyOf(root)
	if err != nil {
		return copied{}, none, err
	}

	var edited []string

	for _, doc := range l.server.documents(ctx) {
		if name := below(root, doc.Path); name != "" {
			edited = append(edited, name)
		}
	}

	read := l.checker.sources(ctx, root)

	files, err := privateCopy(root, one.dir, read, one.files)
	if err != nil {
		l.discard(root)

		return copied{}, none, err
	}

	one.files = files

	return copied{dir: one.dir, read: read}, func() { one.forget(edited) }, nil
}

// stale says that the text changed since the copy was made.
func (l *live) stale(ctx context.Context, root string, made *copied) bool {
	return !maps.Equal(made.read, l.checker.sources(ctx, root))
}

// forget removes files from the copy, so that the next run writes them again.
func (k *projectCopy) forget(names []string) {
	into, err := os.OpenRoot(k.dir)
	if err != nil {
		return
	}

	defer func() { _ = into.Close() }() //nolint:errcheck // nothing was written through it

	for _, name := range names {
		if one, ok := k.files[name]; ok && one.mode&(fs.ModeDir|fs.ModeSymlink) == 0 {
			_ = into.Remove(name) //nolint:errcheck // the next start sweeps it
			delete(k.files, name)
		}
	}
}

// copying is one walk of a project into its copy.
type copying struct {
	into      *os.Root
	unsaved   map[string]string
	had, made map[string]stamp
	root      string
	files     int
	size      int64
}

// privateCopy brings the copy in dir up to the files of root with the unsaved text laid over
// them, given what it wrote there before. Linked folders and .rtly are linked, not copied.
// Nothing is written below root, and no link in dir is followed.
func privateCopy(
	root, dir string, unsaved map[string]string, had map[string]stamp,
) (map[string]stamp, error) {
	into, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open the copy: %w", err)
	}

	defer func() { _ = into.Close() }() //nolint:errcheck // nothing was written through it

	walk := &copying{
		into: into, unsaved: unsaved, had: had, made: map[string]stamp{},
		root: root, files: 0, size: 0,
	}

	err = filepath.WalkDir(root, walk.entry) //nolint:gosec // the project the editor opened
	if err != nil {
		return nil, err //nolint:wrapcheck // the walk's own errors say what failed
	}

	for name, text := range unsaved {
		if _, done := walk.made[name]; done {
			continue
		}

		// A file below a linked folder is refused here, and stays as it is on disk.
		if walk.write(name, []byte(text), ownFile) == nil {
			walk.made[name] = stamp{
				at: time.Time{}, size: int64(len(text)), mode: 0, sum: sha256.Sum256([]byte(text)),
			}
		}
	}

	for name := range had {
		if _, stays := walk.made[name]; !stays {
			_ = into.RemoveAll(name) //nolint:errcheck // gone already, or behind a new link
		}
	}

	return walk.made, nil
}

// write replaces what is at name, a link included, by a file of its own.
func (c *copying) write(name string, text []byte, mode fs.FileMode) error {
	_ = c.into.RemoveAll(name) //nolint:errcheck // writing tells

	return c.into.WriteFile(name, text, mode) //nolint:wrapcheck // the caller says what it did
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
		return c.folder(file, filepath.ToSlash(name), entry)
	default:
		return c.file(file, filepath.ToSlash(name), info)
	}
}

func (c *copying) folder(file, name string, entry fs.DirEntry) error {
	link := entry.Type()&fs.ModeSymlink != 0

	switch {
	case link || name == ".rtly":
		err := c.link(file, name)
		if err != nil || link {
			return err
		}

		return fs.SkipDir
	case strings.HasPrefix(path.Base(name), ".git"):
		return fs.SkipDir
	default:
		return c.mkdir(name)
	}
}

func (c *copying) link(file, name string) error {
	c.made[name] = marked(fs.ModeSymlink)

	to, err := c.into.Readlink(name)
	if err == nil && to == file {
		return nil
	}

	_ = c.into.RemoveAll(name) //nolint:errcheck // linking tells

	err = c.into.Symlink(file, name)
	if err != nil {
		return fmt.Errorf("link into the copy: %w", err)
	}

	return nil
}

func (c *copying) mkdir(name string) error {
	c.made[name] = marked(fs.ModeDir)

	at, err := c.into.Lstat(name)
	if err == nil && at.IsDir() {
		return nil
	}

	_ = c.into.RemoveAll(name) //nolint:errcheck // making tells

	err = c.into.Mkdir(name, ownFolder)
	if err != nil {
		return fmt.Errorf("copy the project: %w", err)
	}

	return nil
}

// marked is the stamp of what is no file.
func marked(mode fs.FileMode) stamp {
	return stamp{at: time.Time{}, size: 0, mode: mode, sum: [sha256.Size]byte{}}
}

// wanted is what the copy of a file should hold, with the editor's text where there is one.
func (c *copying) wanted(name string, info fs.FileInfo) stamp {
	text, unsaved := c.unsaved[name]
	if !unsaved {
		out := marked(info.Mode().Perm())
		out.at, out.size = info.ModTime(), info.Size()

		return out
	}

	out := marked(info.Mode().Perm())
	out.size, out.sum = int64(len(text)), sha256.Sum256([]byte(text))

	return out
}

// holds says that the copy already holds what was wanted.
func (c *copying) holds(name string, want stamp) bool {
	at, err := c.into.Lstat(name)

	return err == nil && at.Mode().IsRegular() && at.Size() == want.size && c.had[name] == want
}

func (c *copying) file(file, name string, info fs.FileInfo) error {
	if !info.Mode().IsRegular() {
		return nil
	}

	want := c.wanted(name, info)

	c.files, c.size = c.files+1, c.size+want.size
	if c.files > mostFiles || c.size > mostBytes {
		return errTooBig
	}

	c.made[name] = want
	if c.holds(name, want) {
		return nil
	}

	text, unsaved := c.unsaved[name]

	body := []byte(text)

	if !unsaved {
		var err error

		body, err = os.ReadFile(file) //nolint:gosec // a file of the trusted project
		if err != nil {
			return fmt.Errorf("copy the project: %w", err)
		}
	}

	err := c.write(name, body, want.mode|ownFile)
	if err != nil {
		return fmt.Errorf("copy the project: %w", err)
	}

	return nil
}

package lsp

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/rattlery/rtly/internal/calls"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pkgdir"
)

var errStrange = errors.New("not a file that is read")

func lockBytes(dir string) ([]byte, error) {
	if pkgdir.Strange(dir, lock.FileName) != "" {
		return nil, errStrange
	}

	return os.ReadFile(filepath.Join(dir, lock.FileName)) //nolint:gosec,wrapcheck // worded by read
}

// kept reads a folder once and answers from memory after that.
type kept struct {
	got   map[string]keptRead
	dir   string
	stamp string
	mu    sync.Mutex
}

type keptRead struct {
	value any
	err   error
}

func keep(dir string) *kept {
	return &kept{got: map[string]keptRead{}, dir: dir, stamp: "", mu: sync.Mutex{}}
}

//nolint:ireturn // T is whatever the caller reads
func once[T any](folder *kept, key string, read func(fs.FS) (T, error)) (T, error) {
	folder.mu.Lock()
	defer folder.mu.Unlock()

	if old, ok := folder.got[key]; ok {
		value, _ := old.value.(T) //nolint:errcheck,revive // the key names the type

		return value, old.err
	}

	var value T

	// The root is closed again, since an open one keeps Windows from replacing the folder.
	root, err := os.OpenRoot(folder.dir)
	if err == nil {
		value, err = read(root.FS())
		_ = root.Close() //nolint:errcheck // only read
	}

	folder.got[key] = keptRead{value: value, err: err}

	return value, err
}

// Open is only here to make a file system: the reads below are the ones used.
func (k *kept) Open(name string) (fs.File, error) {
	root, err := os.OpenRoot(k.dir)
	if err != nil {
		return nil, err //nolint:wrapcheck // the file system's own error
	}
	defer root.Close() //nolint:errcheck // the file stays open

	return root.FS().Open(name) //nolint:wrapcheck // the file system's own error
}

func (k *kept) ReadFile(name string) ([]byte, error) {
	return once(k, "f"+name, func(files fs.FS) ([]byte, error) { return fs.ReadFile(files, name) })
}

func (k *kept) ReadDir(name string) ([]fs.DirEntry, error) {
	return once(k, "d"+name, func(files fs.FS) ([]fs.DirEntry, error) {
		return fs.ReadDir(files, name)
	})
}

func (k *kept) Stat(name string) (fs.FileInfo, error) {
	return once(k, "s"+name, func(files fs.FS) (fs.FileInfo, error) { return fs.Stat(files, name) })
}

// edited is a kept folder with the unsaved text of open files in place of what is on disk.
type edited struct {
	*kept

	text map[string]string
}

func (e edited) ReadFile(name string) ([]byte, error) {
	if text, ok := e.text[name]; ok {
		return []byte(text), nil
	}

	return e.kept.ReadFile(name)
}

// stampOf changes when a file of the folder is added, removed, resized or written again.
func stampOf(dir string) string {
	sum := sha256.New()

	err := filepath.WalkDir( //nolint:gosec // a folder the editor opened
		dir,
		func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}

			info, err := entry.Info()
			if err != nil {
				return err //nolint:wrapcheck // only ends the stamp
			}

			_, err = fmt.Fprintln(sum, path, info.Size(), info.ModTime().UnixNano())

			return err //nolint:wrapcheck // only ends the stamp
		},
	)
	if err != nil {
		return ""
	}

	return hex.EncodeToString(sum.Sum(nil))
}

// calledIndex is every call of one reading of a project.
type calledIndex struct {
	texts map[string]string
	found calls.Found
}

// rtProject is the one index of a project, which holds until its lock file or a file changes.
type rtProject struct {
	own      *kept
	packages map[string]*kept
	index    *calledIndex
	memo     calls.Memo
	dir      string
	lockText []byte
	rows     []lock.Package
	mu       sync.Mutex
	// stale says that files of the project changed on disk.
	stale atomic.Bool
}

func (p *rtProject) read(texts map[string]string) (*calledIndex, error) {
	data, err := lockBytes(p.dir)
	if err != nil {
		return nil, fmt.Errorf("reading rtly.lock: %w", err)
	}

	if p.lockText == nil || !bytes.Equal(data, p.lockText) {
		file, readErr := lock.Read(p.dir)
		if readErr != nil {
			return nil, fmt.Errorf("reading rtly.lock: %w", readErr)
		}

		p.lockText, p.rows = data, file.Packages
		p.packages, p.index = map[string]*kept{}, nil
	}

	if p.stale.Swap(false) || p.own == nil {
		p.own, p.index = keep(p.dir), nil
	}

	pkgs := p.installed()

	if p.index != nil && maps.Equal(texts, p.index.texts) {
		return p.index, nil
	}

	found, err := p.memo.Scan(edited{kept: p.own, text: texts}, pkgs)
	if err != nil {
		return nil, fmt.Errorf("finding the calls: %w", err)
	}

	p.index = &calledIndex{texts: texts, found: found}

	return p.index, nil
}

// installed lists the locked packages that are on disk. One that is new ends the index.
func (p *rtProject) installed() []calls.Package {
	out := make([]calls.Package, 0, len(p.rows))

	for idx := range p.rows {
		row := &p.rows[idx]
		key := row.Name + "@" + row.Version

		files := p.packages[key]
		if files == nil {
			// A link on the way may lead to a host.
			if linkedPackage(p.dir, row) {
				continue
			}

			folder := graph.Folder(p.dir, row.Name, row.Version)

			_, err := os.Stat(folder)
			if err != nil {
				continue
			}

			files = keep(folder)
			files.stamp = stampOf(folder)
			p.packages[key], p.index = files, nil
		}

		out = append(out, calls.Package{Files: files, Name: row.Name, Version: row.Version})
	}

	return out
}

func linkedPackage(dir string, row *lock.Package) bool {
	return slices.ContainsFunc(
		[]string{row.Name, lock.ShortName(row.Name)},
		func(name string) bool {
			return pkgdir.LinkedOnWay(dir, ".rtly/pkgs/"+name+"/"+row.Version)
		},
	)
}

// lookUp gives the call at a byte of a file, read again when its package changed on disk.
func (p *rtProject) lookUp(texts map[string]string, file string, offset int) (*called, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// A package written again and again gets no hover rather than one that never ends.
	for range 3 {
		index, err := p.read(texts)
		if err != nil {
			return nil, nil //nolint:nilnil // a project that cannot be read has no hover
		}

		hit := slices.IndexFunc(index.found.Uses, func(use calls.Use) bool {
			return use.File == file && use.Start <= offset && offset < use.End
		})
		if hit < 0 {
			return nil, nil //nolint:nilnil // not on a call
		}

		use := index.found.Uses[hit]
		key := use.Package + "@" + use.Version
		files := p.packages[key]

		if stampOf(files.dir) != files.stamp {
			delete(p.packages, key)
			p.index = nil

			continue
		}

		return p.callOf(index, &use, files.stamp), nil
	}

	return nil, nil //nolint:nilnil // no hover
}

func (p *rtProject) callOf(index *calledIndex, use *calls.Use, stamp string) *called {
	out := new(called)
	out.stamp, out.use = stamp, *use

	for idx := range p.rows {
		if p.rows[idx].Name == use.Package && p.rows[idx].Version == use.Version {
			out.row = p.rows[idx]
		}
	}

	for _, used := range index.found.Used {
		for _, item := range used.Functions {
			if used.Name == use.Package && item.Name == use.Function {
				out.item = item
			}
		}
	}

	return out
}

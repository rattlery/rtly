package fetch

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"sync/atomic"

	"github.com/rattlery/rtly/internal/pack"
	"golang.org/x/sync/errgroup"
)

const (
	readers = 16
	// readBudget is the most of a folder that is held in memory ahead of its use.
	readBudget = 256 << 20
	// mostEntries is the archive format's limit on the entries of a package.
	mostEntries = 100000
	// perEntry is what a tar holds for an entry besides its bytes.
	perEntry = 1024
)

// Windows takes milliseconds to open a file, so a folder's files are read many at once.
type readAhead struct {
	fs.FS

	held map[string]*heldFile
	size int
}

type heldFile struct {
	info fs.FileInfo
	data []byte
}

func readFolder(folder string) *readAhead {
	return readUpTo(folder, readBudget, mostEntries)
}

// readUpTo reads nothing of a folder that no archive can hold, which archive.Write then says.
func readUpTo(folder string, budget int64, most int) *readAhead {
	root := os.DirFS(folder)
	out := &readAhead{FS: root, held: map[string]*heldFile{}, size: 0}

	names, size, ok := regularFiles(root, most)
	if !ok {
		return out
	}

	read := make([]*heldFile, len(names))

	var (
		group errgroup.Group
		taken atomic.Int64
	)

	group.SetLimit(readers)

	for index, name := range names {
		group.Go(func() error {
			defer func() { _ = recover() }() //nolint:errcheck // the file is then read again

			read[index] = hold(root, name, func(size int64) bool {
				return taken.Add(size) <= budget || taken.Add(-size) < 0
			})

			return nil
		})
	}

	_ = group.Wait() //nolint:errcheck // nothing returns an error

	for index, one := range read {
		if one != nil {
			out.held[names[index]] = one
		}
	}

	out.size = int(min(size, MaxArchive))

	return out
}

// regularFiles also gives the bytes of a tar of them. It is false on a name or a count that
// no archive takes.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func regularFiles(root fs.FS, most int) ([]string, int64, bool) {
	var names []string

	size, entries, holds := int64(perEntry), 0, true
	list := func(name string, entry fs.DirEntry, err error) error {
		if err != nil || name == "." {
			return err
		}

		entries++
		if entries > most || !pack.Holdable(name) {
			holds = false

			return fs.SkipAll
		}

		if !entry.Type().IsRegular() {
			return nil
		}

		info, err := entry.Info()
		if err != nil {
			return err //nolint:wrapcheck // the next walk reports it
		}

		names = append(names, name)
		size += info.Size() + perEntry

		return nil
	}
	err := fs.WalkDir(root, ".", list)

	return names, size, holds && err == nil
}

// hold gives nil for a file that does not fit or was not read whole.
func hold(root fs.FS, name string, fits func(int64) bool) *heldFile {
	file, err := root.Open(name)
	if err != nil {
		return nil
	}

	defer file.Close() //nolint:errcheck // it was only read

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !fits(info.Size()) {
		return nil
	}

	data := bytes.NewBuffer(make([]byte, 0, info.Size()+bytes.MinRead))

	_, err = data.ReadFrom(io.LimitReader(file, info.Size()+1))
	if err != nil || int64(data.Len()) != info.Size() {
		return nil
	}

	return &heldFile{info: info, data: data.Bytes()}
}

func (r *readAhead) Open(name string) (fs.File, error) {
	one, ok := r.held[name]
	if !ok {
		return r.FS.Open(name) //nolint:wrapcheck // the folder's own error
	}

	return &memoryFile{Reader: bytes.NewReader(one.data), info: one.info}, nil
}

func (r *readAhead) ReadDir(name string) ([]fs.DirEntry, error) {
	return fs.ReadDir(r.FS, name) //nolint:wrapcheck // the folder's own error
}

type memoryFile struct {
	*bytes.Reader

	info fs.FileInfo
}

func (f *memoryFile) Stat() (fs.FileInfo, error) { return f.info, nil }

func (*memoryFile) Close() error { return nil }

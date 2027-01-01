package fetch

import (
	"bytes"
	"io/fs"
	"os"

	"golang.org/x/sync/errgroup"
)

const readers = 16

const perEntry = 1024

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
	root := os.DirFS(folder)

	var names []string

	list := func(name string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			names = append(names, name)
		}

		return nil
	}
	_ = fs.WalkDir(root, ".", list) //nolint:errcheck // the next walk reports it

	read := make([]*heldFile, len(names))

	var group errgroup.Group

	group.SetLimit(readers)

	for index, name := range names {
		group.Go(func() error {
			defer func() { _ = recover() }() //nolint:errcheck // the file is then read again

			read[index] = hold(root, name)

			return nil
		})
	}

	_ = group.Wait() //nolint:errcheck // nothing returns an error

	out := &readAhead{FS: root, held: make(map[string]*heldFile, len(names)), size: perEntry}

	for index, one := range read {
		if one != nil {
			out.held[names[index]] = one
			out.size += len(one.data) + perEntry
		}
	}

	return out
}

func hold(root fs.FS, name string) *heldFile {
	file, err := root.Open(name)
	if err != nil {
		return nil
	}

	defer file.Close() //nolint:errcheck // it was only read

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxArchive {
		return nil
	}

	data := bytes.NewBuffer(make([]byte, 0, info.Size()+bytes.MinRead))

	_, err = data.ReadFrom(file)
	if err != nil {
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

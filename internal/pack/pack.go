// Package pack builds the upload archive of a project, the same bytes every time.
package pack

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/rattlery/core/manifest"
)

const (
	ManifestFile = "rattlery.json"
	maxArchive   = 20 << 20
	maxUnpacked  = 100 << 20
	maxEntries   = 5000
	modeFile     = 0o644
	modeExec     = 0o755
	execBits     = 0o111
)

var (
	ErrNoManifest = errors.New("no " + ManifestFile + " at the project root")
	ErrTooBig     = errors.New(
		"the project is over the upload limits: 20 MiB packed, 100 MiB unpacked, 5000 files",
	)
	ErrUnsafe = errors.New("the project holds something that is not a plain file or folder")
)

type File struct {
	Path string
	Size int64
}

type Result struct {
	Name    string
	Version string
	Files   []File
	Archive []byte
}

func Pack(dir string) (Result, error) {
	path := filepath.Join(dir, ManifestFile)

	raw, err := os.ReadFile(path) //nolint:gosec // fixed name in the project
	if errors.Is(err, fs.ErrNotExist) {
		return Result{}, ErrNoManifest
	}

	if err != nil {
		return Result{}, fmt.Errorf("read manifest: %w", err)
	}

	man, code := manifest.Parse(raw)
	if code != "" {
		return Result{}, fmt.Errorf("manifest refused: %w", code)
	}

	files, err := list(dir)
	if err != nil {
		return Result{}, err
	}

	archive, err := build(dir, files)
	if err != nil {
		return Result{}, err
	}

	return Result{Name: man.Name, Version: man.Version, Files: files, Archive: archive}, nil
}

func build(dir string, files []File) ([]byte, error) {
	var buf bytes.Buffer

	zip, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, fmt.Errorf("compress: %w", err)
	}

	writer := tar.NewWriter(zip)

	for _, file := range files {
		err = add(writer, dir, file)
		if err != nil {
			return nil, err
		}
	}

	err = writer.Close()
	if err != nil {
		return nil, fmt.Errorf("write archive: %w", err)
	}

	err = zip.Close()
	if err != nil {
		return nil, fmt.Errorf("write archive: %w", err)
	}

	if buf.Len() > maxArchive {
		return nil, ErrTooBig
	}

	return buf.Bytes(), nil
}

type walker struct {
	dir   string
	files []File
	total int64
}

func list(dir string) ([]File, error) {
	walk := &walker{dir: dir, files: nil, total: 0}

	err := filepath.WalkDir(dir, walk.visit)
	if err != nil {
		return nil, fmt.Errorf("walk project: %w", err)
	}

	if len(walk.files) > maxEntries || walk.total > maxUnpacked {
		return nil, ErrTooBig
	}

	slices.SortFunc(walk.files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })

	return walk.files, nil
}

func (w *walker) visit(path string, entry fs.DirEntry, err error) error {
	if err != nil {
		return fmt.Errorf("walk: %w", err)
	}

	rel, err := filepath.Rel(w.dir, path)
	if err != nil {
		return fmt.Errorf("walk: %w", err)
	}

	slash := filepath.ToSlash(rel)

	switch {
	case rel == ".":
		return nil
	case hidden(slash) && entry.IsDir():
		return filepath.SkipDir
	case hidden(slash), entry.IsDir():
		return nil
	}

	info, err := entry.Info()
	if err != nil || !info.Mode().IsRegular() || !utf8.ValidString(slash) {
		return fmt.Errorf("%w: %s", ErrUnsafe, slash)
	}

	w.total += info.Size()
	w.files = append(w.files, File{Path: slash, Size: info.Size()})

	return nil
}

func hidden(rel string) bool {
	if rel == ManifestFile {
		return false
	}

	for part := range strings.SplitSeq(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}

	return false
}

func add(writer *tar.Writer, dir string, file File) error {
	path := filepath.Join(dir, filepath.FromSlash(file.Path))

	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("stat %s: %w", file.Path, err)
	}

	mode := int64(modeFile)
	if info.Mode()&execBits != 0 {
		mode = modeExec
	}

	data, err := os.ReadFile(path) //nolint:gosec // the path is walked inside the project folder
	if err != nil {
		return fmt.Errorf("read %s: %w", file.Path, err)
	}

	hdr := new(tar.Header)
	hdr.Typeflag, hdr.Name, hdr.Mode = tar.TypeReg, file.Path, mode
	hdr.Size, hdr.Format = int64(len(data)), tar.FormatPAX

	err = writer.WriteHeader(hdr)
	if err != nil {
		return fmt.Errorf("write %s: %w", file.Path, err)
	}

	_, err = writer.Write(data)
	if err != nil {
		return fmt.Errorf("write %s: %w", file.Path, err)
	}

	return nil
}

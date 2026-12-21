// Package pack builds the upload archive of a project, the same bytes every time.
package pack

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing/fstest"
	"time"
	"unicode/utf8"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/core/manifest"
)

const (
	ManifestFile = "rattlery.json"
	maxArchive   = 20 << 20
	maxUnpacked  = 100 << 20
	maxEntries   = 5000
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
	Source  archive.Source
}

func Pack(dir string) (Result, error) {
	manPath := filepath.Join(dir, ManifestFile)

	raw, err := os.ReadFile(manPath) //nolint:gosec // fixed name in the project
	if errors.Is(err, fs.ErrNotExist) {
		return Result{}, ErrNoManifest
	}

	if err != nil {
		return Result{}, fmt.Errorf("read manifest: %w", err)
	}

	man, code := manifest.Parse(raw)
	if code != "" {
		return Result{}, fmt.Errorf("manifest refused: %w: %s", code, manifestDetail(code, raw))
	}

	files, err := list(dir)
	if err != nil {
		return Result{}, err
	}

	source, err := SourceOf(dir)
	if err != nil {
		return Result{}, err
	}

	stated, err := restate(&man, source)
	if err != nil {
		return Result{}, err
	}

	packed, err := build(listed(dir, files, stated))
	if err != nil {
		return Result{}, err
	}

	return Result{
		Name: man.Name, Version: man.Version, Files: files, Archive: packed, Source: source,
	}, nil
}

func Sources(dir string) ([]File, error) {
	files, err := list(dir)
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(files, func(file File) bool { return file.Path == ManifestFile }), nil
}

func SourceOf(dir string) (archive.Source, error) {
	bare, err := Sources(dir)
	if err != nil {
		return archive.Source{}, err
	}

	var tar bytes.Buffer

	err = archive.Write(&tar, listed(dir, bare, nil))
	if err != nil {
		return archive.Source{}, fmt.Errorf("write archive: %w", err)
	}

	source, err := archive.SourceHash(tar.Bytes())
	if err != nil {
		return archive.Source{}, fmt.Errorf("hash source: %w", err)
	}

	return source, nil
}

func restate(man *manifest.Manifest, source archive.Source) ([]byte, error) {
	man.Files = slices.Clone(man.Files)

	for idx := range man.Files {
		if man.Files[idx].Role == "source" {
			man.Files[idx].Hash = source.Hash
			man.Files[idx].Size = source.Size

			break
		}
	}

	key, code := manifest.CacheKey(*man)
	if code != "" {
		return nil, fmt.Errorf("manifest refused: %w", code)
	}

	man.CacheKey = key

	data, err := manifest.Encode(*man)
	if err != nil {
		return nil, fmt.Errorf("manifest refused: %w", err)
	}

	return data, nil
}

func build(files fs.FS) ([]byte, error) {
	var buf bytes.Buffer

	zip, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, fmt.Errorf("compress: %w", err)
	}

	err = archive.Write(zip, files)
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

type only struct {
	fs.FS

	keep     map[string]bool
	manifest fstest.MapFS
}

func listed(dir string, files []File, stated []byte) fs.FS {
	keep := map[string]bool{".": true}

	for _, file := range files {
		keep[file.Path] = true

		for parent := path.Dir(file.Path); parent != "."; parent = path.Dir(parent) {
			keep[parent] = true
		}
	}

	var swap fstest.MapFS

	if stated != nil {
		swap = fstest.MapFS{ManifestFile: {Data: stated, Mode: 0, ModTime: time.Time{}, Sys: nil}}
	}

	return only{FS: os.DirFS(dir), keep: keep, manifest: swap}
}

func (o only) Open(name string) (fs.File, error) {
	if name == ManifestFile && o.manifest != nil {
		return o.manifest.Open(name) //nolint:wrapcheck // an fs.File of the stated manifest
	}

	return o.FS.Open(name) //nolint:wrapcheck // an fs.File of the project
}

func (o only) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(o.FS, name)
	if err != nil {
		return nil, fmt.Errorf("read folder: %w", err)
	}

	entries = slices.DeleteFunc(entries, func(entry fs.DirEntry) bool {
		return !o.keep[path.Join(name, entry.Name())]
	})

	if name != "." || o.manifest == nil {
		return entries, nil
	}

	info, err := fs.Stat(o.manifest, ManifestFile)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}

	for idx, entry := range entries {
		if entry.Name() == ManifestFile {
			entries[idx] = fs.FileInfoToDirEntry(info)
		}
	}

	return entries, nil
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

func (w *walker) visit(full string, entry fs.DirEntry, err error) error {
	if err != nil {
		return fmt.Errorf("walk: %w", err)
	}

	rel, err := filepath.Rel(w.dir, full)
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

const keywordsKey = "keywords"

var manifestKeys = []string{ //nolint:gochecknoglobals // fixed list of the manifest's top-level fields
	"cache_key",
	"deps",
	"description",
	"files",
	"format",
	keywordsKey,
	"license",
	"name",
	"toolchain",
	"version",
}

func manifestDetail(code manifest.Code, raw []byte) string {
	var members map[string]json.RawMessage

	err := json.Unmarshal(raw, &members)
	if err != nil {
		members = nil
	}

	switch code { //nolint:exhaustive // the field codes share one wording
	case manifest.CodeMissingField:
		return "add the missing field(s): " + strings.Join(missingKeys(members), ", ")
	case manifest.CodeUnknownField:
		return "remove the unknown field(s): " + strings.Join(unknownKeys(members), ", ")
	case manifest.CodeFormat:
		return "\"format\" must be " + holds("format")
	case manifest.CodeNotCanonical, manifest.CodeNotObject, manifest.CodeManifestSize:
		return "the file is not a valid manifest object in canonical JSON"
	default:
		key := strings.ToLower(string(code))

		return "\"" + key + "\" must be " + holds(key)
	}
}

func missingKeys(members map[string]json.RawMessage) []string {
	var missing []string

	for _, key := range manifestKeys {
		if _, ok := members[key]; !ok && key != keywordsKey {
			missing = append(missing, key)
		}
	}

	return missing
}

func unknownKeys(members map[string]json.RawMessage) []string {
	var extra []string

	for key := range members {
		if !slices.Contains(manifestKeys, key) {
			extra = append(extra, key)
		}
	}

	slices.Sort(extra)

	return extra
}

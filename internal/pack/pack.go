// Package pack builds the upload archive of a project, the same bytes every time.
package pack

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"github.com/rattlery/core/envfile"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	ManifestFile = "rattlery.json"
	dirMode      = 0o750
	fileMode     = 0o600
	programMode  = 0o700
)

var (
	ErrNoManifest = errors.New("no " + ManifestFile + " at the project root")
	ErrSpelled    = errors.New("the manifest's name is spelled another way")
	ErrUnsafe     = errors.New("the project holds something that is not a plain file or folder")
)

type File struct {
	Path string
	Size int64
}

type Result struct {
	Name        string
	Version     string
	Description string
	Deps        []manifest.Dep
	Files       []File
	Archive     []byte
	// Manifest is the rattlery.json inside Archive.
	Manifest []byte
	Source   archive.Source
	read     []byte
	// seen names the files the walk met, whether or not they are in Archive.
	seen     []string
	Warnings []string
	// Borrowed tells that Archive holds the repository's licence, which the folder has none of.
	Borrowed bool
}

func ReadManifest(dir string) ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(dir, ManifestFile)) //nolint:gosec // fixed name
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}

	raw, err = swap.Text(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestFile, err)
	}

	return raw, nil
}

// respelt is the entry of dir that is the manifest's name in another spelling, or empty.
func respelt(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}

	found := ""

	for _, entry := range entries {
		if entry.Name() == ManifestFile {
			return ""
		}

		if strings.EqualFold(entry.Name(), ManifestFile) {
			found = entry.Name()
		}
	}

	return found
}

func stateOf(dir string) (manifest.Manifest, []byte, error) {
	if name := respelt(dir); name != "" {
		return manifest.Manifest{}, nil, fmt.Errorf(
			"%w: rename %s to %s",
			ErrSpelled,
			name,
			ManifestFile,
		)
	}

	raw, err := ReadManifest(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return manifest.Manifest{}, nil, ErrNoManifest
	}

	if err != nil {
		return manifest.Manifest{}, nil, fmt.Errorf("read manifest: %w", err)
	}

	man, code := Parse(raw)
	if code != "" {
		return manifest.Manifest{}, nil, Refused(code, raw)
	}

	return man, raw, nil
}

// Pack leaves out a dependency with no manifest to name, and never stops on rtly.lock.
func Pack(dir string) (Result, error) { return NewListing(dir).Pack() }

func (l *Listing) Pack() (Result, error) { return packOf(l, withLicences) }

// PackWithoutLicence is Pack as rtly did it before it took the repository's licence.
func PackWithoutLicence(dir string) (Result, error) { return packOf(NewListing(dir), asTheyAre) }

func packOf(listing *Listing, lend lender) (Result, error) {
	dir := listing.Dir

	man, read, err := stateOf(dir)
	if err != nil {
		return Result{}, err
	}

	files, left, err := listing.walk()
	if err != nil {
		return Result{}, err
	}

	seen := slices.Concat(left.ignored, left.unholdable)
	for _, file := range files {
		seen = append(seen, file.Path)
	}

	files, added, err := lend(dir, files)
	if err != nil {
		return Result{}, err
	}

	man.Name = lock.Moved(man.Name)

	man.Deps, err = Known(dir, man.Name, man.Deps)
	if err != nil {
		return Result{}, err
	}

	for i := range man.Deps {
		man.Deps[i].Name = lock.Moved(man.Deps[i].Name)
	}

	borrowed := len(added) > 0

	out, err := seal(listing, lend, &man, files, added)
	if err != nil {
		return Result{}, err
	}

	out.Name, out.Version, out.Description = man.Name, man.Version, man.Description
	out.Deps, out.Borrowed, out.read, out.seen = man.Deps, borrowed, read, seen

	return out, nil
}

// seal builds again where a listed file is gone, so that the source hash leaves it out too.
func seal(
	listing *Listing, lend lender, man *manifest.Manifest, files []File, added fstest.MapFS,
) (Result, error) {
	var out Result

	var gone []string

	for range 2 {
		source, err := hashLent(listing, lend)
		if err != nil {
			return Result{}, err
		}

		stated, err := restate(man, source)
		if err != nil {
			return Result{}, err
		}

		added[ManifestFile] = &fstest.MapFile{Data: stated, Mode: 0, ModTime: time.Time{}, Sys: nil}
		tree := listed(listing.Dir, files, added)

		out.Archive, err = build(tree)
		if err != nil {
			return Result{}, err
		}

		out.Manifest, out.Source, out.Files, gone = stated, source, nil, nil

		for _, file := range files {
			if tree.opened[file.Path] {
				out.Files = append(out.Files, file)
			} else {
				gone = append(gone, file.Path)
			}
		}

		if len(gone) == 0 {
			return out, nil
		}
	}

	out.Warnings = []string{"not in the archive, since they were removed or replaced while it " +
		"was packed, so run it again: " + shown(gone)}

	return out, nil
}

func Sources(dir string) ([]File, error) { return NewListing(dir).Sources() }

func (l *Listing) Sources() ([]File, error) {
	files, _, err := l.walk()
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(
		slices.Clone(files),
		func(file File) bool { return file.Path == ManifestFile },
	), nil
}

// CopyTree copies the files a package ships, all but its manifest.
func CopyTree(from, dest string) error { return NewListing(from).CopyTree(dest) }

func (l *Listing) CopyTree(dest string) error {
	from := l.Dir

	files, err := l.Sources()
	if err != nil {
		return fmt.Errorf("list files: %w", err)
	}

	for _, file := range files {
		rel := filepath.FromSlash(file.Path)

		raw, err := os.ReadFile(filepath.Join(from, rel)) //nolint:gosec // the project
		if err != nil {
			return fmt.Errorf("read %s: %w", file.Path, err)
		}

		mode := fs.FileMode(fileMode)

		info, err := os.Stat(filepath.Join(from, rel))
		if err == nil && info.Mode()&0o100 != 0 {
			mode = programMode
		}

		target := filepath.Join(dest, rel)

		err = os.MkdirAll(filepath.Dir(target), dirMode)
		if err != nil {
			return fmt.Errorf("copy %s: %w", file.Path, err)
		}

		err = os.WriteFile(target, raw, mode) //nolint:gosec // inside the work folder
		if err != nil {
			return fmt.Errorf("copy %s: %w", file.Path, err)
		}
	}

	return nil
}

func SourceOf(dir string) (archive.Source, error) { return NewListing(dir).SourceOf() }

func (l *Listing) SourceOf() (archive.Source, error) { return hashLent(l, withLicences) }

func hashLent(l *Listing, lend lender) (archive.Source, error) {
	dir := l.Dir

	bare, err := l.Sources()
	if err != nil {
		return archive.Source{}, err
	}

	bare, added, err := lend(dir, bare)
	if err != nil {
		return archive.Source{}, err
	}

	var tar bytes.Buffer

	tree := listed(dir, bare, added)

	err = steadily(tree, func() error {
		tar.Reset()

		return archive.Write(&tar, tree)
	})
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
		return nil, Refused(code, nil)
	}

	man.CacheKey = key

	data, err := manifest.Encode(*man)
	if err != nil {
		return nil, fmt.Errorf("manifest refused: %w", err)
	}

	return data, nil
}

// steadily writes again when a file goes away between being listed and being read.
func steadily(tree only, write func() error) error {
	var err error

	for range 3 {
		clear(tree.opened)

		err = write()
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, archive.CodeBadType) {
			break
		}
	}

	return err
}

func build(tree only) ([]byte, error) {
	var buf bytes.Buffer

	err := steadily(tree, func() error {
		buf.Reset()

		return compress(&buf, tree)
	})
	if err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

func compress(out io.Writer, files fs.FS) error {
	zip, err := gzip.NewWriterLevel(out, gzip.BestCompression)
	if err != nil {
		return fmt.Errorf("compress: %w", err)
	}

	err = archive.Write(zip, files)
	if err != nil {
		return fmt.Errorf("write archive: %w", err)
	}

	err = zip.Close()
	if err != nil {
		return fmt.Errorf("write archive: %w", err)
	}

	return nil
}

type only struct {
	fs.FS

	keep, opened map[string]bool
	over         fstest.MapFS
	dir          string
}

func listed(dir string, files []File, over fstest.MapFS) only {
	keep := map[string]bool{".": true}

	for _, file := range files {
		keep[file.Path] = true

		for parent := path.Dir(file.Path); parent != "."; parent = path.Dir(parent) {
			keep[parent] = true
		}
	}

	return only{FS: os.DirFS(dir), dir: dir, keep: keep, opened: map[string]bool{}, over: over}
}

func (o only) Open(name string) (fs.File, error) {
	o.opened[name] = true

	if o.over[name] != nil {
		return o.over.Open(name) //nolint:wrapcheck // an fs.File of an added file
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

	for idx, entry := range entries {
		if entry.Type()&fs.ModeSymlink == 0 {
			continue
		}

		slash := path.Join(name, entry.Name())

		_, followErr := follow(o.dir, filepath.Join(o.dir, filepath.FromSlash(slash)), slash)
		if followErr != nil {
			return nil, followErr
		}

		info, statErr := fs.Stat(o.FS, slash)
		if statErr != nil {
			return nil, fmt.Errorf("follow link: %w", statErr)
		}

		entries[idx] = fs.FileInfoToDirEntry(info)
	}

	if name != "." {
		return entries, nil
	}

	return overlay(entries, o.over)
}

type walker struct {
	ignored        map[string]bool
	dir, unread    string
	files, doubted []File
	launcher       bool
	userRC         bool
}

func list(dir string) ([]File, omitted, error) {
	ignored, unread := ignoredAndWhy(dir)
	walk := &walker{
		dir:      dir,
		files:    nil,
		doubted:  nil,
		ignored:  ignored,
		unread:   unread,
		launcher: false,
		userRC:   false,
	}

	err := filepath.WalkDir(dir, walk.visit)
	if err != nil {
		return nil, omitted{}, fmt.Errorf("walk project: %w", err)
	}

	left, err := walk.settle()
	if err != nil {
		return nil, omitted{}, err
	}

	slices.SortFunc(walk.files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })

	return walk.files, left, nil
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
	case entry.IsDir() && skippedFolder(slash):
		return filepath.SkipDir
	case entry.IsDir():
		w.nested(full, slash)

		return nil
	case hidden(slash), bazelLink(full, entry):
		return nil
	}

	return w.add(full, slash, entry)
}

func notReal(slash string, err error) error {
	if errors.Is(err, ErrUnsafe) {
		return err
	}

	return fmt.Errorf(
		"%w: %s. rtly packs only real files: if it is a link, replace it with a copy, "+
			"then run rtly publish", ErrUnsafe, slash,
	)
}

func (w *walker) special(slash string) bool {
	switch {
	case slash == launcher:
		w.launcher = true
	case slash == userRC:
		w.userRC = true
	case slash == lockFile && newLock(w.dir):
	default:
		return false
	}

	return true
}

func (w *walker) add(full, slash string, entry fs.DirEntry) error {
	if w.special(slash) {
		return nil
	}

	skipped := isIgnored(w.ignored, slash)

	stat := entry.Info
	if entry.Type()&fs.ModeSymlink != 0 {
		stat = func() (fs.FileInfo, error) { return follow(w.dir, full, slash) }
	}

	info, err := stat()
	if err != nil || !info.Mode().IsRegular() || !utf8.ValidString(slash) {
		if skipped {
			return nil
		}

		return notReal(slash, err)
	}

	file := File{Path: slash, Size: info.Size()}
	if skipped || !Holdable(slash) {
		w.doubted = append(w.doubted, file)
	} else {
		w.files = append(w.files, file)
	}

	return nil
}

func follow(dir, full, slash string) (fs.FileInfo, error) {
	root, rootErr := realPath(dir)
	target, targetErr := realPath(full)

	err := errors.Join(rootErr, targetErr)
	if err != nil {
		return nil, fmt.Errorf("%w: %s is a broken link: %w", ErrUnsafe, slash, err)
	}

	rel, err := filepath.Rel(root, target)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("%w: %s is a link that leaves the package", ErrUnsafe, slash)
	}

	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() || hidden(filepath.ToSlash(rel)) {
		return nil, fmt.Errorf(
			"%w: %s is a link to a folder or to a file the package leaves out",
			ErrUnsafe,
			slash,
		)
	}

	return info, nil
}

func realPath(name string) (string, error) {
	abs, err := filepath.Abs(name)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", name, err)
	}

	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", name, err)
	}

	return resolved, nil
}

// Bazel makes these links beside MODULE.bazel on every build.
func bazelLink(full string, entry fs.DirEntry) bool {
	if entry.Type()&fs.ModeSymlink == 0 {
		return false
	}

	root, err := filepath.Abs(filepath.Dir(full))
	if err != nil {
		return false
	}

	own := []string{"bazel-bin", "bazel-out", "bazel-testlogs", "bazel-" + filepath.Base(root)}
	if !slices.Contains(own, entry.Name()) {
		return false
	}

	_, err = os.Stat(filepath.Join(root, "MODULE.bazel"))

	return err == nil
}

// envFolder is the one dot folder a package ships: the environment its tests run in.
var envFolder = path.Dir(envfile.Path) //nolint:gochecknoglobals // fixed by core

// dotFiles gives the files of the environment folder that would stay out anywhere else.
func dotFiles(files []File) []string {
	var out []string

	for _, file := range files {
		inside, found := strings.CutPrefix(file.Path, envFolder+"/")
		if found && (strings.HasPrefix(inside, ".") || strings.Contains(inside, "/.")) {
			out = append(out, file.Path)
		}
	}

	return out
}

// skippedFolder tells whether the walk leaves this folder out with all it holds.
func skippedFolder(rel string) bool {
	return rel != envFolder && rel != path.Dir(envFolder) && hidden(rel)
}

func hidden(rel string) bool {
	if rel == ManifestFile {
		return false
	}

	// The environment folder ships its dot files, but never a clone's own git folder or file.
	if inside, found := strings.CutPrefix(rel, envFolder+"/"); found {
		return slices.Contains(strings.Split(inside, "/"), ".git")
	}

	for part := range strings.SplitSeq(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}

	return false
}

const (
	depsKey     = "deps"
	filesKey    = "files"
	keywordsKey = "keywords"
)

var manifestKeys = []string{ //nolint:gochecknoglobals // fixed list of the manifest's top-level fields
	"cache_key",
	depsKey,
	"description",
	filesKey,
	"format",
	keywordsKey,
	"license",
	"name",
	"toolchain",
	"version",
}

func Refused(code manifest.Code, raw []byte) error {
	return fmt.Errorf(
		"rattlery.json is not valid (%w): %s. Fix it, or delete the file and run: rtly init",
		code, manifestDetail(code, raw),
	)
}

func manifestDetail(code manifest.Code, raw []byte) string {
	var members map[string]json.RawMessage

	err := json.Unmarshal(raw, &members)
	if err != nil {
		members = nil
	}

	_, read, err := readLayout(raw)
	if err == nil && len(read.twice) > 0 {
		return "remove the second " + lined(read.twice[:1])
	}

	switch code { //nolint:exhaustive // the field codes share one wording
	case manifest.CodeMissingField:
		return addFields(missingKeys(members))
	case manifest.CodeUnknownField:
		return "remove the unknown field(s): " + lined(read.unknown)
	case manifest.CodeFormat:
		return "\"format\" must be " + holds("format")
	case manifest.CodeNotCanonical, manifest.CodeNotObject, manifest.CodeManifestSize:
		if found := fault(raw); found != "" {
			return found
		}

		return "the file is not one JSON object in the form rtly init writes"
	default:
		key := strings.ToLower(string(code))

		return "\"" + key + "\" must be " + holds(key)
	}
}

func addFields(missing []string) string {
	text := "add the missing field(s): " + strings.Join(missing, ", ")
	if slices.Contains(missing, "license") {
		text += ". For the licence run: rtly init --license MIT, with your own SPDX id"
	}

	return text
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

func lined(keys []keyAt) string {
	out := make([]string, 0, len(keys))
	for _, at := range keys {
		out = append(out, fmt.Sprintf("%s (line %d)", at.key, at.line))
	}

	return strings.Join(out, ", ")
}

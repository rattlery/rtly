package lsp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing/fstest"
	"time"

	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/promise"
)

const (
	commandCompare = "rattlery.server.comparePromises"
	viewPromises   = "promises"
	compareTitle   = "Compare with my last version"
	reworded       = "check it is not weaker"
)

var errNoHub = errors.New("this server was given no hub")

// ownPackage is one package of the workspace, as it is and as it was last published.
type ownPackage struct {
	now, last *promise.Source
	nowErr    error
	dir, name string
	version   string
	hash      [sha256.Size]byte
}

type promises struct {
	server *Server
	known  map[string]*ownPackage
	mu     sync.Mutex
}

func registerPromises(s *Server) {
	self := &promises{server: s, known: map[string]*ownPackage{}, mu: sync.Mutex{}}

	s.Listeners = append(s.Listeners, self.forget)
	s.Register(Feature{
		Hover: nil, Complete: nil, Actions: nil, Hints: nil, Requests: nil,
		Lenses:   self.lenses,
		Changed:  self.changed,
		Commands: map[string]Handler{commandCompare: self.compare},
		Views: map[string]func(context.Context, ViewAsk) (Page, error){
			viewPromises: self.view,
		},
		Langs: []string{LanguageRattle},
		Job:   Packages,
	})
}

// forget drops what is known of the packages in a folder that was closed.
func (p *promises) forget(method, folder string) {
	if method != methodFolders {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	maps.DeleteFunc(p.known, func(dir string, _ *ownPackage) bool { return inFolder(folder, dir) })
}

// packageDir is the folder of the package that a file or folder of the workspace is in.
func (p *promises) packageDir(at string) (string, bool) {
	for dir := at; p.server.inWorkspace(fileURI(dir)); dir = filepath.Dir(dir) {
		_, err := os.Stat(filepath.Join(dir, pack.ManifestFile))
		if err == nil {
			return dir, !strings.Contains(filepath.ToSlash(dir)+"/", installedPackages)
		}

		if dir == filepath.Dir(dir) {
			break
		}
	}

	return "", false
}

// read is the package as the editor has it now, parsed again only after a change. With soon, it
// answers with the reading before the change and reads the change in the background.
func (p *promises) read(dir string, soon bool) ownPackage {
	name := manifestName(dir)
	files, err := p.sources(dir)

	var all []byte
	for _, file := range slices.Sorted(maps.Keys(files)) {
		all = fmt.Appendf(all, "%s %d\n", file, len(files[file].Data))
		all = append(all, files[file].Data...)
	}

	hash := sha256.Sum256(all)

	p.mu.Lock()
	defer p.mu.Unlock()

	found := p.known[dir]
	if found == nil || found.name != name {
		found = &ownPackage{
			now: nil, last: nil, nowErr: nil, dir: dir, name: name, version: "",
			hash: [sha256.Size]byte{},
		}
		p.known[dir] = found
	}

	switch {
	case err != nil:
		found.now, found.nowErr, found.hash = nil, err, hash
	case found.hash == hash:
	case soon && found.now != nil:
		found.hash = hash

		p.server.background(func(context.Context) {
			now, nowErr := promise.Read(files, crateName(name))

			p.mu.Lock()
			if found.hash == hash {
				found.now, found.nowErr = now, nowErr
			}
			p.mu.Unlock()

			p.server.Refresh("lenses", "view:"+viewPromises)
		})
	default:
		found.hash = hash
		found.now, found.nowErr = promise.Read(files, crateName(name))
	}

	return *found
}

// compared says whether the last version of the package in dir was read.
func (p *promises) compared(dir string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	found := p.known[dir]

	return found != nil && found.last != nil
}

//nolint:gocritic // the signature is Feature's
func (p *promises) changed(_ context.Context, place Place) {
	if dir, ok := p.packageDir(filepath.Dir(place.Doc.Path)); ok && p.compared(dir) {
		p.server.Refresh("view:" + viewPromises)
	}
}

// sources has the files on disk, with the unsaved text of the open ones.
func (p *promises) sources(dir string) (fstest.MapFS, error) {
	root := os.DirFS(dir)
	out := fstest.MapFS{}

	for _, folder := range []string{"src", "lemmas"} {
		_, err := fs.Stat(root, folder)
		if err != nil {
			continue
		}

		err = fs.WalkDir(root, folder, func(name string, entry fs.DirEntry, err error) error {
			ext := path.Ext(name)
			if err != nil || !entry.Type().IsRegular() || ext != RattleExtension && ext != ".antt" {
				return err
			}

			data, err := fs.ReadFile(root, name)
			out[name] = &fstest.MapFile{Data: data, Mode: 0, ModTime: time.Time{}, Sys: nil}

			return err //nolint:wrapcheck // wrapped below
		})
		if err != nil {
			return nil, fmt.Errorf("%w: %w", promise.ErrUnread, err)
		}
	}

	for name, text := range p.server.openSources(dir) {
		out[name] = &fstest.MapFile{Data: []byte(text), Mode: 0, ModTime: time.Time{}, Sys: nil}
	}

	return out, nil
}

func manifestName(dir string) string {
	raw, err := pack.ReadManifest(dir)
	if err != nil {
		return ""
	}

	var man struct {
		Name string `json:"name"`
	}

	err = json.Unmarshal(raw, &man)
	if err != nil {
		return ""
	}

	return lock.Moved(man.Name)
}

func crateName(name string) string { return strings.ReplaceAll(path.Base(name), "-", "_") }

// compare reads the newest published version of the package, which the user asked for.
func (p *promises) compare(ctx context.Context, raw json.RawMessage) (any, error) {
	args, err := argsIn(raw)
	if err != nil {
		return nil, err
	}

	dir, ok := PathOf(args.Folder)
	if ok {
		dir, ok = p.packageDir(dir)
	}

	if !ok {
		return nil, &Error{Code: codeInvalidParams, Message: "no package is open there"}
	}

	name := p.read(dir, false).name //nolint:contextcheck // only a lens reads in the background

	version, last, err := p.published(ctx, dir, name)
	if fetch.NoSuchPackage(err) {
		return nil, &Error{Code: codeInternal, Message: name + " has no published version yet"}
	}

	if err != nil {
		return nil, &Error{Code: codeInternal, Message: "not compared: " + err.Error()}
	}

	p.mu.Lock()
	p.known[dir].version, p.known[dir].last = version, last
	p.mu.Unlock()

	p.server.Refresh("lenses", "view:"+viewPromises)

	return nil, nil //nolint:nilnil // the lenses and the view show the answer
}

func (p *promises) published(
	ctx context.Context, dir, name string,
) (string, *promise.Source, error) {
	spec, err := fetch.ParseSpec(name)
	if err != nil {
		return "", nil, fmt.Errorf("%s names no package: %w", pack.ManifestFile, err)
	}

	project, _ := p.server.ProjectDir(fileURI(dir))

	if p.server.hub == nil {
		return "", nil, errNoHub
	}

	client, err := p.server.hub(project)
	if err != nil {
		return "", nil, err
	}

	version, err := client.Resolve(ctx, spec)
	if err != nil {
		return "", nil, fmt.Errorf("finding the last version: %w", err)
	}

	temp, err := os.MkdirTemp("", "rtly-last-")
	if err != nil {
		return "", nil, fmt.Errorf("make a folder: %w", err)
	}

	defer func() { _ = os.RemoveAll(temp) }() //nolint:errcheck // a temporary folder

	// The empty folder has no rtly.toml, whose rules are for dependencies and not for your own.
	got, err := client.Fetch(ctx, temp, name+"@"+version)
	if err != nil {
		return "", nil, fmt.Errorf("fetching %s: %w", version, err)
	}

	into := filepath.Join(temp, "pkg")

	err = fetch.Unpack(got.Data, into)
	if err != nil {
		return "", nil, fmt.Errorf("unpacking %s: %w", version, err)
	}

	last, err := promise.Read(os.DirFS(into), crateName(name))
	if err != nil {
		return "", nil, fmt.Errorf("reading %s: %w", version, err)
	}

	return version, last, nil
}

// changes are those since the last version, when both sides were read.
func (o *ownPackage) changes() []diff.Change {
	if o.last == nil || o.now == nil {
		return nil
	}

	return promise.Compare(o.last, o.now)
}

func compareLens(dir, title string, where Range) Lens {
	return Lens{
		Command: &Command{
			Title: title, Command: commandCompare,
			Arguments: []any{projectArgs{
				Folder: fileURI(dir), Name: "", Version: "", Bin: false, Example: false,
			}},
		},
		Range: where,
	}
}

//nolint:gocritic // the signature is Feature's
func (p *promises) lenses(_ context.Context, place Place) []Lens {
	dir, ok := p.packageDir(filepath.Dir(place.Doc.Path))
	if !ok || place.File == nil {
		return nil
	}

	name, inside := within(dir, place.Doc.Path)
	if !inside || !strings.HasPrefix(name, "src/") {
		return nil
	}

	encoding := p.server.Encoding()
	lineOf := func(offset int) Range {
		at := place.Doc.Position(offset, encoding)

		return Range{Start: at, End: at}
	}

	if !p.compared(dir) {
		for index := range place.File.Items {
			item := &place.File.Items[index]
			if published(item) && len(item.Clauses) > 0 {
				return []Lens{compareLens(dir, compareTitle, lineOf(item.At.Start))}
			}
		}

		return nil
	}

	own := p.read(dir, true) //nolint:contextcheck // a background reading outlives the request
	if own.nowErr != nil {
		return []Lens{compareLens(dir, "Not compared: "+own.nowErr.Error(), lineOf(0))}
	}

	return own.lensesOf(name, place.File, lineOf)
}

// lensesOf names over each function of the file what it no longer states.
func (o *ownPackage) lensesOf(name string, file *ide.File, lineOf func(int) Range) []Lens {
	lost, changed := map[string][]string{}, map[string][]string{}

	for _, change := range o.changes() {
		switch {
		case !change.Weaker:
		case promise.Reworded(&change):
			changed[change.Covers] = append(changed[change.Covers], change.Name)
		default:
			lost[change.Covers] = append(lost[change.Covers], change.Name)
		}
	}

	var out []Lens

	for index := range file.Items {
		item := &file.Items[index]
		if item.Kind != ide.Func {
			continue
		}

		covers := promise.Covers(crateName(o.name), name, item)
		if names := lost[covers]; names != nil {
			title := "Drops a promise of " + o.version + ": " + strings.Join(names, ", ")
			out = append(out, compareLens(o.dir, title, lineOf(item.At.Start)))
		}

		if names := changed[covers]; names != nil {
			title := "Changed since " + o.version + ", " + reworded + ": " +
				strings.Join(names, ", ")
			out = append(out, compareLens(o.dir, title, lineOf(item.At.Start)))
		}
	}

	return out
}

func published(item *ide.Item) bool { return item.Kind == ide.Func && item.Public && !item.Test }

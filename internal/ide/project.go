package ide

import (
	"context"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/swap"
)

type Target struct {
	File, Package, Version string
	Item                   Item
	Local                  bool
	Sure                   Certainty
}

type Ref struct {
	File                string
	At                  Span
	Sure                Certainty
	InContract, InProof bool
}

type Call struct {
	From, To Target
	At       Span
}

// Project is one project and the packages its lock names.
type Project struct {
	disk, open map[string]*source
	names      map[string]string
	// done closes when the reading asked for last has ended.
	done chan struct{}
	dir  string
	mu   sync.Mutex
	// crates says that locked packages are named by their crate too.
	crates bool
}

// source is one reading of one file, which is parsed when first asked for.
type source struct {
	file               *File
	path, text, module string
	pkg, version       string
	once               sync.Once
}

func (s *source) parsed() *File {
	s.once.Do(func() { s.file = Read(s.path, s.text) })

	return s.file
}

// Open reads the project in the background.
func Open(dir string) *Project {
	ready := make(chan struct{})
	close(ready)

	made := &Project{
		dir: filepath.Clean(dir), disk: map[string]*source{}, open: map[string]*source{},
		names: map[string]string{}, done: ready, mu: sync.Mutex{}, crates: false,
	}
	made.later(made.load)

	return made
}

func key(name string) string {
	name = filepath.Clean(name)
	volume := filepath.VolumeName(name)

	return strings.ToUpper(volume) + name[len(volume):]
}

// Edit takes the unsaved text of an open file.
func (p *Project) Edit(name, text string) {
	name = key(name)
	made := &source{
		file: nil, path: name, text: text, module: "", pkg: "", version: "", once: sync.Once{},
	}

	inside, err := filepath.Rel(p.dir, name)
	if err == nil {
		made.module = ModuleOf(filepath.ToSlash(inside))
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if old := p.disk[name]; old != nil {
		made.module, made.pkg, made.version = old.module, old.pkg, old.version
	}

	p.open[name] = made
}

// Close goes back to what is on disk.
func (p *Project) Close(name string) {
	p.mu.Lock()
	delete(p.open, key(name))
	p.mu.Unlock()

	p.Changed(name)
}

// Reload reads the whole project from disk again, for an editor that reports no file events.
func (p *Project) Reload() {
	p.later(p.load)
}

// Changed reads files again that changed on disk.
func (p *Project) Changed(paths ...string) {
	paths = slices.Clone(paths)

	p.later(func() {
		for _, name := range paths {
			base := filepath.Base(name)
			if base == lock.FileName {
				p.load()

				return
			}

			p.reread(key(name))
		}
	})
}

func isSource(name string) bool {
	ext := filepath.Ext(name)

	return ext == ".rt" || ext == ".antt"
}

func walk(into map[string]*source, dir, pkg, version string) {
	root := os.DirFS(dir)
	names := sourceNames(root)
	read := make([]*source, len(names))

	spread(len(names), func(index int) {
		data, err := fs.ReadFile(root, names[index])
		if err != nil {
			return
		}

		full := key(filepath.Join(dir, filepath.FromSlash(names[index])))
		read[index] = &source{
			file: nil, path: full, text: unmarked(data), module: ModuleOf(names[index]),
			pkg: pkg, version: version, once: sync.Once{},
		}
	})

	for _, one := range read {
		if one != nil {
			into[one.path] = one
		}
	}
}

func sourceNames(root fs.FS) []string {
	var names []string

	//nolint:errcheck // what cannot be read is left out
	_ = fs.WalkDir(
		root,
		".",
		func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return fs.SkipDir
			}

			if entry.IsDir() {
				hidden := name != "." && strings.HasPrefix(entry.Name(), ".")
				if hidden || entry.Name() == "target" || entry.Name() == "node_modules" {
					return fs.SkipDir
				}

				return nil
			}

			if entry.Type().IsRegular() && isSource(name) {
				names = append(names, name)
			}

			return nil
		},
	)

	return names
}

// unmarked drops the byte order mark, which editors count as no character.
func unmarked(data []byte) string {
	text, err := swap.Text(data)
	if err != nil {
		return string(data)
	}

	return string(text)
}

// ModuleOf is the module that a file is, from its path below the crate.
func ModuleOf(name string) string {
	parts := strings.Split(strings.TrimSuffix(name, path.Ext(name)), "/")
	for index := len(parts) - 1; index >= 0; index-- {
		if parts[index] == "src" {
			parts = parts[index+1:]

			break
		}
	}

	if last := len(parts) - 1; last >= 0 {
		if slices.Contains([]string{"lib", "main", kwMod}, parts[last]) {
			parts = parts[:last]
		}
	}

	return strings.Join(parts, "::")
}

// Now never waits: the last reading of the disk and the current text.
func (p *Project) Now() *Snapshot {
	p.mu.Lock()
	defer p.mu.Unlock()

	files := make(map[string]*source, len(p.disk)+len(p.open))
	maps.Copy(files, p.disk)
	maps.Copy(files, p.open)

	return &Snapshot{files: files, names: p.names, found: nil, order: nil, once: sync.Once{}}
}

// Wait is Now once everything asked for has been read.
func (p *Project) Wait(ctx context.Context) (*Snapshot, error) {
	p.mu.Lock()
	done := p.done
	p.mu.Unlock()

	select {
	case <-done:
		return p.Now(), nil
	case <-ctx.Done():
		return nil, ctx.Err() //nolint:wrapcheck // the caller's own context
	}
}

// NameCrates also names locked packages by the crate their build file declares. Only a trusted
// folder asks for it. True means that the project is being read again for it.
func (p *Project) NameCrates() bool {
	p.mu.Lock()
	asked := p.crates
	p.crates = true
	p.mu.Unlock()

	if !asked {
		p.later(p.load)
	}

	return !asked
}

// later runs one reading after the ones asked for before.
func (p *Project) later(read func()) {
	p.mu.Lock()
	defer p.mu.Unlock()

	before, done := p.done, make(chan struct{})
	p.done = done

	go func() {
		defer close(done)
		// A reading that panics keeps the one before it, and the server stays up.
		defer func() { _ = recover() }() //nolint:errcheck // the panic is dropped on purpose

		<-before
		read()
	}()
}

func (p *Project) reread(name string) {
	inside, err := filepath.Rel(p.dir, name)
	if err != nil || !filepath.IsLocal(inside) || !isSource(name) {
		return
	}

	p.mu.Lock()
	old := p.disk[name]
	p.mu.Unlock()

	info, err := os.Lstat(name)

	var data []byte

	if err == nil && info.Mode().IsRegular() {
		data, err = os.ReadFile(name) //nolint:gosec // a source file inside the project
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if err != nil || data == nil {
		delete(p.disk, name)

		return
	}

	made := &source{
		file: nil, path: name, text: unmarked(data), module: ModuleOf(filepath.ToSlash(inside)),
		pkg: "", version: "", once: sync.Once{},
	}
	if old != nil {
		made.module, made.pkg, made.version = old.module, old.pkg, old.version
	}

	p.disk[name] = made
}

// load reads the project and its locked packages. What cannot be read is left out.
func (p *Project) load() {
	disk, names := map[string]*source{}, map[string]string{}
	walk(disk, p.dir, "", "")

	p.mu.Lock()
	crates := p.crates
	p.mu.Unlock()

	file, err := lock.Read(p.dir)
	if err == nil {
		for index := range file.Packages {
			p.pack(disk, names, &file.Packages[index])
		}

		if crates {
			p.nameByCrate(names, file.Packages)
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.disk, p.names = disk, names
}

func (p *Project) pack(disk map[string]*source, names map[string]string, row *lock.Package) {
	// A link on the way may lead to a host.
	for _, name := range []string{row.Name, lock.ShortName(row.Name)} {
		if pkgdir.LinkedOnWay(p.dir, path.Join(".rtly/pkgs", name, row.Version)) {
			return
		}
	}

	short, long := lock.Modules(row.Name)
	for _, alias := range []string{row.ModuleName(), short, long} {
		names[alias] = row.Name
	}

	walk(disk, graph.Folder(p.dir, row.Name, row.Version), row.Name, row.Version)
}

// nameByCrate adds the crate name of each package that was read.
func (p *Project) nameByCrate(names map[string]string, rows []lock.Package) {
	for index := range rows {
		row := &rows[index]
		if names[row.ModuleName()] != row.Name {
			continue
		}

		folder := graph.Folder(p.dir, row.Name, row.Version)

		crate := strings.ReplaceAll(declaredCrate(folder), "-", "_")
		if crate != "" && names[crate] == "" {
			names[crate] = row.Name
		}
	}
}

package initman

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/pack"
)

const (
	moduleName    = "MODULE.bazel"
	buildName     = "BUILD.bazel"
	gitignore     = ".gitignore"
	ignoredDir    = ".rtly"
	stdLabel      = "@rattle//library/std"
	libSource     = "src/lib.rt"
	mainSource    = "src/main.rt"
	spareModule   = "project"
	ownModules    = "rtly_"
	maxPackages   = 64
	maxEntries    = 20000
	maxSourceRead = 1 << 20
	sourceRole    = "source"
	coreDep       = "core"
	kilobyte      = 1 << 10
)

// Takeover is what moving a project from another tool writes and leaves open.
type Takeover struct {
	// Tool is the file that was read, empty where there are only BUILD files.
	Tool string
	// Root is the folder nothing is written outside of.
	Root string
	// Top is the folder of the project, slash separated below Root.
	Top string
	// Packages has each dependency before what uses it, and the project itself last.
	Packages []*Package
	Bare     []Bare
	Skipped  []string
	Unread   []string
	Lost     []string
	Open     []string
}

// Package is one folder that becomes a Bazel module.
type Package struct {
	// Dir is slash separated and below Root.
	Dir, Module, Name, Version, License, Description string
	Keywords                                         []string
	// Want is the range the user of the package states.
	Want   string
	Crates []Crate
	Writes []Planned
	needs  []*Package
}

type Crate struct {
	Name, Path string
	Binary     bool
}

type Planned struct {
	Path, Body string
	Append     bool
}

// Bare is a dependency that no folder gives. It is never written.
type Bare struct{ Name, Want, Repo string }

type spot struct{ top, rel string }

type mover struct {
	out     *Takeover
	root    *os.Root
	loaded  map[string]*Package
	open    map[string]bool
	index   map[string][]candidate
	listed  map[string]map[string]fs.FileMode
	modules map[string]bool
	// top is the folder of the project itself.
	top string
}

// candidate is a folder whose tool file declares a name.
type candidate struct{ dir, version string }

// PlanTakeover reads the project in dir and writes nothing. It gives nil where there is nothing to
// take over.
func PlanTakeover(ctx context.Context, dir string) (*Takeover, error) {
	_, err := os.Lstat(filepath.Join(dir, pack.ManifestFile))
	if err == nil {
		return nil, nil //nolint:nilnil // nothing to take over is no error
	}

	where, err := moveRoot(ctx, dir)
	if err != nil {
		return nil, err
	}

	root, err := os.OpenRoot(where.top)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", where.top, err)
	}
	defer root.Close() //nolint:errcheck // only read here

	move := &mover{
		top: where.rel,
		out: &Takeover{
			Tool:     "",
			Root:     where.top,
			Top:      where.rel,
			Packages: nil,
			Bare:     nil,
			Skipped:  nil,
			Unread:   nil,
			Lost:     nil,
			Open:     nil,
		},
		root: root, loaded: map[string]*Package{}, open: map[string]bool{}, index: nil,
		listed: map[string]map[string]fs.FileMode{}, modules: map[string]bool{},
	}

	return move.plan(where.rel)
}

func moveRoot(ctx context.Context, dir string) (spot, error) {
	full, err := realPath(dir)
	if err != nil {
		return spot{}, err
	}

	out, gitErr := pack.Git(ctx, dir, "rev-parse", "--show-toplevel")
	if gitErr == nil {
		top, topErr := realPath(strings.TrimSpace(string(out)))
		if topErr != nil {
			return spot{}, topErr
		}

		rel, relErr := filepath.Rel(top, full)
		if relErr == nil && filepath.IsLocal(rel) {
			return spot{top: top, rel: filepath.ToSlash(rel)}, nil
		}
	}

	return spot{top: full, rel: "."}, nil
}

func realPath(dir string) (string, error) {
	full, err := filepath.Abs(dir)
	if err == nil {
		full, err = filepath.EvalSymlinks(full)
	}

	if err != nil {
		return "", fmt.Errorf("find %s: %w", dir, err)
	}

	return full, nil
}

func (m *mover) has(name string) bool {
	_, err := m.root.Lstat(filepath.FromSlash(name))

	return err == nil
}

// isFile tells whether name is a file of exactly this spelling, which Windows and macOS do not
// check by themselves.
func (m *mover) isFile(name string) bool {
	dir := path.Dir(name)

	entries, seen := m.listed[dir]
	if !seen {
		entries = map[string]fs.FileMode{}

		found, err := fs.ReadDir(m.root.FS(), dir)
		if err != nil {
			found = nil
		}

		for _, entry := range found {
			entries[entry.Name()] = entry.Type()
		}

		m.listed[dir] = entries
	}

	kind, found := entries[path.Base(name)]
	if kind&fs.ModeSymlink != 0 {
		info, err := m.root.Stat(filepath.FromSlash(name))

		return err == nil && info.Mode().IsRegular()
	}

	return found && kind.IsRegular()
}

// read gives a regular file below the root, and nothing that a link takes out of it.
func (m *mover) read(name string, limit int64) ([]byte, error) {
	info, err := m.root.Stat(filepath.FromSlash(name))
	if err != nil {
		return nil, fmt.Errorf(
			"%w: %s cannot be read: %s",
			ErrForeign,
			Shown(name),
			Shown(err.Error()),
		)
	}

	switch {
	case !info.Mode().IsRegular():
		return nil, fmt.Errorf("%w: %s is not a plain file", ErrForeign, Shown(name))
	case info.Size() > limit:
		return nil, fmt.Errorf("%w: %s is larger than %d KB, which rtly does not read", ErrForeign,
			Shown(name), limit/kilobyte)
	default:
	}

	raw, err := m.root.ReadFile(filepath.FromSlash(name))
	if err != nil {
		return nil, fmt.Errorf(
			"%w: %s cannot be read: %s",
			ErrForeign,
			Shown(name),
			Shown(err.Error()),
		)
	}

	return raw, nil
}

func (m *mover) toolIn(dir string) string {
	for _, tool := range []string{MaracaFile, CargoFile} {
		if m.isFile(path.Join(dir, tool)) {
			return tool
		}
	}

	return ""
}

func (m *mover) moduleAbove(dir string) bool {
	for dir != "." {
		dir = path.Dir(dir)
		if m.isFile(path.Join(dir, moduleName)) {
			return true
		}
	}

	return false
}

func (m *mover) plan(dir string) (*Takeover, error) {
	m.out.Tool = m.toolIn(dir)

	switch {
	case m.out.Tool == MaracaFile && m.isFile(path.Join(dir, CargoFile)):
		m.out.Skipped = append(m.out.Skipped, CargoFile)
	case m.out.Tool != "":
	case m.isFile(path.Join(dir, moduleName)), m.moduleAbove(dir), !m.rattleBuilds(dir):
		return nil, nil //nolint:nilnil // nothing to take over is no error
	default:
		return m.buildsOnly(dir), nil
	}

	_, err := m.load(dir, m.out.Tool)
	if err != nil {
		return nil, err
	}

	return m.out, nil
}

// walk calls visit for each file below dir, links not followed.
func (m *mover) walk(dir string, visit func(name string)) {
	seen := 0

	visitor := func(name string, entry fs.DirEntry, err error) error {
		seen++

		switch {
		case seen > maxEntries:
			m.leftf("only the first %d files and folders of %s were looked at", maxEntries,
				Shown(dir))

			return fs.SkipAll
		case err != nil:
			return fs.SkipDir
		case entry.IsDir() && name != dir && skipped(entry.Name()):
			return fs.SkipDir
		case entry.Type().IsRegular():
			visit(name)
		default:
		}

		return nil
	}
	_ = fs.WalkDir(m.root.FS(), dir, visitor) //nolint:errcheck // what cannot be read is not found
}

func skipped(name string) bool { return bazel.Skipped(name) || name == "target" }

// walkModule is walk without the folders that are modules of their own.
func (m *mover) walkModule(dir string, visit func(name string)) {
	var others []string

	m.walk(dir, func(name string) {
		if path.Base(name) == moduleName && path.Dir(name) != dir {
			others = append(others, path.Dir(name)+"/")
		}
	})
	m.walk(dir, func(name string) {
		if !slices.ContainsFunc(others, func(other string) bool {
			return strings.HasPrefix(name, other)
		}) {
			visit(name)
		}
	})
}

func (m *mover) rattleBuilds(dir string) bool {
	found := false

	m.walkModule(dir, func(name string) {
		if found || !slices.Contains(bazel.BuildNames(), path.Base(name)) {
			return
		}

		raw, err := m.read(name, maxSourceRead)
		found = err == nil && strings.Contains(string(raw), "@rattle//")
	})

	return found
}

func (m *mover) buildsOnly(dir string) *Takeover {
	pkg := &Package{
		Dir: dir, Module: m.moduleFor("", dir), Name: "", Version: "", License: "", Description: "",
		Keywords: nil, Want: "", Crates: nil, Writes: nil, needs: nil,
	}
	m.smallFiles(pkg, moduleText(pkg, nil))
	m.walkModule(dir, func(name string) {
		if unreadFile(path.Base(name)) {
			m.out.Unread = append(m.out.Unread, shortPath(dir, name))
		}
	})
	m.out.Packages = append(m.out.Packages, pkg)

	return m.out
}

func unreadFile(name string) bool {
	return name == "rattlebell.json" || name == "rack.toml" || name == "rattle.toml"
}

// UnreadIn names the files of other tools in dir that rtly does not read.
func UnreadIn(dir string) []string {
	var out []string

	for _, name := range []string{"rattlebell.json", "rack.toml", "rattle.toml"} {
		_, err := os.Lstat(filepath.Join(dir, name))
		if err == nil {
			out = append(out, name)
		}
	}

	return out
}

func shortPath(base, name string) string {
	rel, err := filepath.Rel(filepath.FromSlash(base), filepath.FromSlash(name))
	if err != nil {
		return Shown(name)
	}

	return Shown(filepath.ToSlash(rel))
}

// moduleFor gives a module name Bazel takes, from the stated name or else the folder.
func (m *mover) moduleFor(name, dir string) string {
	folder := filepath.Base(filepath.Join(m.out.Root, filepath.FromSlash(dir)))
	found := spareModule

	for _, one := range []string{name, strings.ToLower(folder)} {
		if moduleRE.MatchString(one) && one != "rattle" && !strings.HasPrefix(one, ownModules) {
			found = one

			break
		}
	}

	unique := found
	for i := 2; m.modules[unique]; i++ {
		unique = fmt.Sprintf("%s_%d", found, i)
	}

	m.modules[unique] = true

	return unique
}

func (m *mover) lose(dir string, keys ...string) {
	for _, key := range keys {
		text := key
		if dir != m.top {
			text = Shown(dir) + ": " + text
		}

		if !slices.Contains(m.out.Lost, text) {
			m.out.Lost = append(m.out.Lost, text)
		}
	}
}

func (m *mover) leftf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	if !slices.Contains(m.out.Open, line) {
		m.out.Open = append(m.out.Open, line)
	}
}

// fits tells whether the hub's rules take what one field of man states.
func fits(change func(man *manifest.Manifest)) bool {
	zero := manifest.FormatHash([32]byte{})
	man := manifest.Manifest{
		Name: "local/package", Version: firstVersion, Description: "local", License: "MIT",
		Keywords: nil, Toolchain: zero, CacheKey: "", Deps: nil,
		Files: []manifest.File{{Role: sourceRole, Hash: zero, Size: 1}},
	}
	change(&man)
	_, code := manifest.CacheKey(man)

	return code == ""
}

func (m *mover) fields(pkg *Package, read *foreign) {
	m.version(pkg, read.version)

	if fits(func(man *manifest.Manifest) { man.License = read.license }) {
		pkg.License = read.license
	} else if read.license != "" {
		m.lose(pkg.Dir, "license "+Shown(read.license)+" (not an SPDX id)")
	}

	text, _ := sentences(plainText(read.description))
	if text != "" && fits(func(man *manifest.Manifest) { man.Description = text }) {
		pkg.Description = text
	} else if read.description != "" {
		m.lose(pkg.Dir, "description (not plain text)")
	}

	for _, word := range read.keywords {
		more := append(slices.Clone(pkg.Keywords), word)
		if fits(func(man *manifest.Manifest) { man.Keywords = more }) {
			pkg.Keywords = more
		} else {
			m.lose(pkg.Dir, "keyword "+Shown(word))
		}
	}
}

func (m *mover) version(pkg *Package, version string) {
	switch {
	case version == "":
	case versionRE.MatchString(version) &&
		fits(func(man *manifest.Manifest) { man.Version = version }):
		pkg.Version = version
	default:
		m.lose(pkg.Dir, "version "+Shown(version)+" (not x.y.z)")
	}
}

// load plans the package of dir after the folders it depends on.
func (m *mover) load(dir, tool string) (*Package, error) {
	if found, ok := m.loaded[dir]; ok {
		return found, nil
	}

	file := path.Join(dir, tool)

	raw, err := m.read(file, maxForeign)
	if err != nil {
		return nil, err
	}

	read, err := parseForeign(tool, Shown(file), raw)
	if err != nil {
		return nil, err
	}

	if dir == m.top && tool == MaracaFile &&
		!crateRE.MatchString(strings.ReplaceAll(read.name, "-", "_")) {
		return nil, fmt.Errorf(
			"%w: %s names the package %s, which Rattle does not take",
			ErrForeign,
			tool,
			Shown(read.name),
		)
	}

	pkg := &Package{
		Dir: dir, Module: "", Name: read.name, Version: "", License: "", Description: "",
		Keywords: nil, Want: "", Crates: nil, Writes: nil, needs: nil,
	}
	m.open[dir] = true

	defer delete(m.open, dir)

	err = m.fill(pkg, read)
	if err != nil {
		return nil, err
	}

	m.loaded[dir] = pkg
	m.out.Packages = append(m.out.Packages, pkg)

	return pkg, nil
}

func (m *mover) fill(pkg *Package, read *foreign) error {
	m.fields(pkg, read)

	for _, key := range read.lost {
		m.lose(pkg.Dir, Shown(key))
	}

	for _, name := range UnreadIn(filepath.Join(m.out.Root, filepath.FromSlash(pkg.Dir))) {
		m.out.Unread = append(m.out.Unread, shortPath(".", path.Join(pkg.Dir, name)))
	}

	err := m.nameModule(pkg, read.name)
	if err != nil {
		return err
	}

	if m.has(path.Join(pkg.Dir, moduleName)) && !m.ours(pkg.Dir) ||
		pkg.Dir == m.top && m.moduleAbove(pkg.Dir) {
		m.kept(pkg, read)

		return nil
	}

	return m.build(pkg, read)
}

// nameModule takes the name MODULE.bazel states, or makes one.
func (m *mover) nameModule(pkg *Package, name string) error {
	file := path.Join(pkg.Dir, moduleName)
	stated := ""

	if m.isFile(file) {
		text, err := m.read(file, maxSourceRead)
		if err != nil {
			return err
		}

		stated = bazel.ModuleStated(string(text))
	}

	if moduleRE.MatchString(stated) {
		pkg.Module, m.modules[stated] = stated, true
	} else {
		pkg.Module = m.moduleFor(name, pkg.Dir)
	}

	return nil
}

// ours tells that rtly wrote the MODULE.bazel of dir, so a later run finishes what is missing.
func (m *mover) ours(dir string) bool {
	raw, err := m.read(path.Join(dir, moduleName), maxSourceRead)

	return err == nil && strings.Contains(string(raw), strings.TrimSpace(bazel.ModuleHead))
}

// buildsOf is the text of every BUILD file below dir.
func (m *mover) buildsOf(dir string) string {
	var text []byte

	m.walk(dir, func(name string) {
		if slices.Contains(bazel.BuildNames(), path.Base(name)) {
			raw, err := m.read(name, maxSourceRead)
			if err == nil {
				text = append(text, raw...)
			}
		}
	})

	return string(text)
}

// kept is a package that has its Bazel module already, so no build file is written for it.
func (m *mover) kept(pkg *Package, read *foreign) {
	for _, crate := range read.crates {
		name, where := strings.ReplaceAll(crate.name, "-", "_"), path.Clean(crate.path)
		if !pathRE.MatchString(where) || !filepath.IsLocal(filepath.FromSlash(where)) {
			where = "."
		}

		if crateRE.MatchString(name) {
			pkg.Crates = append(pkg.Crates, Crate{Name: name, Path: where, Binary: false})
		}
	}

	if pkg.Dir != m.top {
		return
	}

	m.leftf("%s was there already, so no build file was written", moduleName)

	builds := m.buildsOf(pkg.Dir)

	for _, dep := range read.deps {
		name := strings.ReplaceAll(dep.name, "-", "_")
		if !strings.Contains(builds, ":"+name+`"`) &&
			!strings.Contains(builds, "@"+name+"//") {
			m.leftf("check that your build files have the dependency %s %s", Shown(dep.name),
				Shown(dep.want))
		}
	}
}

func (m *mover) build(pkg *Package, read *foreign) error {
	labels := map[string]string{}

	for _, dep := range read.deps {
		if dep.path == "" && (dep.name == stdDep || dep.name == coreDep) {
			continue
		}

		label, err := m.depend(pkg, read.tool, dep)
		if err != nil {
			return err
		}

		labels[dep.name] = label
	}

	m.targets(pkg, read, labels)
	m.smallFiles(pkg, moduleText(pkg, closure(pkg)))

	return nil
}

// wantedCrate is a crate whose name and folder are fine, before it is known what it gets.
type wantedCrate struct {
	Crate

	stated string
	deps   []string
}

// targets plans one BUILD file for each folder that has crates.
func (m *mover) targets(pkg *Package, read *foreign, labels map[string]string) {
	var dirs []string

	inDir := map[string][]wantedCrate{}
	names := map[string]bool{}

	for _, one := range read.crates {
		labels[one.name] = ""

		crate, ok := m.crate(pkg, one)
		if !ok {
			continue
		}

		if names[crate.Name] {
			m.leftf("two crates are called %s, so one got no target", crate.Name)

			continue
		}

		names[crate.Name] = true

		if _, seen := inDir[crate.Path]; !seen {
			dirs = append(dirs, crate.Path)
		}

		inDir[crate.Path] = append(inDir[crate.Path],
			wantedCrate{Crate: crate, stated: one.name, deps: one.deps})
	}

	given := map[string][]wantedCrate{}

	for _, dir := range dirs {
		given[dir] = m.assign(pkg, dir, inDir[dir])
		for _, one := range given[dir] {
			labels[one.stated] = "//" + strings.TrimPrefix(dir, ".") + ":" + one.Name
		}
	}

	for _, dir := range dirs {
		if len(given[dir]) > 0 {
			m.buildFile(pkg, read, dir, given[dir], labels)
		}
	}
}

// assign gives the library and the program of one folder to its crates.
func (m *mover) assign(pkg *Package, dir string, crates []wantedCrate) []wantedCrate {
	full := path.Join(pkg.Dir, dir)
	lib, main := m.isFile(path.Join(full, libSource)), m.isFile(path.Join(full, mainSource))

	if !lib && !main {
		m.leftf("%s has no %s or %s, so %s got no target", Shown(full), libSource, mainSource,
			crateNames(crates))

		return nil
	}

	out := pick(crates, sourceFiles{lib: lib, main: main})
	if lib && main && len(out) == 1 {
		m.leftf("%s has no target: add a rattle_binary for it", Shown(path.Join(full, mainSource)))
	}

	var rest []wantedCrate

	for _, one := range crates {
		if !slices.ContainsFunc(out, func(got wantedCrate) bool { return got.Name == one.Name }) {
			rest = append(rest, one)
		}
	}

	if len(rest) > 0 {
		m.leftf("%s shares the folder %s with %s, so it got no target", crateNames(rest),
			Shown(full), crateNames(out))
	}

	for _, one := range out {
		pkg.Crates = append(pkg.Crates, one.Crate)
	}

	return out
}

type sourceFiles struct{ lib, main bool }

// pick gives the crates that get a target: a folder has one library and one program at most.
func pick(crates []wantedCrate, has sourceFiles) []wantedCrate {
	if !has.lib || !has.main || len(crates) == 1 {
		first := crates[0]
		first.Binary = has.main && !has.lib

		return []wantedCrate{first}
	}

	program := programOf(crates)
	library := (program + 1) % len(crates)
	out := []wantedCrate{crates[min(library, program)], crates[max(library, program)]}
	out[0].Binary, out[1].Binary = program < library, program > library

	return out
}

// programOf picks the crate that depends on another one of its folder, else the last.
func programOf(crates []wantedCrate) int {
	for index, one := range crates {
		if slices.ContainsFunc(crates, func(other wantedCrate) bool {
			return slices.Contains(one.deps, other.stated)
		}) {
			return index
		}
	}

	return len(crates) - 1
}

func crateNames(crates []wantedCrate) string {
	const few = 3

	names := make([]string, 0, few)
	for _, one := range crates[:min(few, len(crates))] {
		names = append(names, one.Name)
	}

	out := strings.Join(names, ", ")
	if len(crates) > few {
		out += fmt.Sprintf(" and %d more", len(crates)-few)
	}

	return out
}

func (m *mover) labelsOf(read *foreign, names []string, labels map[string]string) []string {
	out := []string{stdLabel}

	for _, name := range names {
		label, known := labels[name]

		switch {
		case name == stdDep || name == coreDep:
		case label != "":
			out = append(out, label)
		case !known && !slices.ContainsFunc(read.deps, func(dep foreignDep) bool {
			return dep.name == name
		}):
			m.bare(Bare{Name: name, Want: "", Repo: ""})
		default:
		}
	}

	return out
}

func (m *mover) bare(dep Bare) {
	if !slices.ContainsFunc(m.out.Bare, func(one Bare) bool { return one.Name == dep.Name }) {
		m.out.Bare = append(m.out.Bare, dep)
	}
}

// crate checks the name and folder of a crate against what a build file may hold.
func (m *mover) crate(pkg *Package, one foreignCrate) (Crate, bool) {
	out := Crate{Name: strings.ReplaceAll(one.name, "-", "_"), Path: ".", Binary: false}
	if !crateRE.MatchString(out.Name) {
		m.leftf("the crate %s has no name Rattle takes, so it got no target", Shown(one.name))

		return out, false
	}

	if one.path != "" {
		out.Path = path.Clean(one.path)
	}

	if !m.below(out.Path, path.Join(pkg.Dir, out.Path)) {
		m.leftf("the folder %s of crate %s is not inside the project, so it got no target",
			Shown(one.path), out.Name)

		return out, false
	}

	return out, true
}

// below tells whether a stated path stays in its package and is a folder of the repository.
func (m *mover) below(stated, full string) bool {
	return pathRE.MatchString(stated) && filepath.IsLocal(filepath.FromSlash(stated)) &&
		m.inside(full)
}

// inside tells whether dir is a folder that no link takes out of the root.
func (m *mover) inside(dir string) bool {
	resolved, err := filepath.EvalSymlinks(filepath.Join(m.out.Root, filepath.FromSlash(dir)))
	if err != nil {
		return false
	}

	rel, err := filepath.Rel(m.out.Root, resolved)
	if err != nil || filepath.ToSlash(rel) != path.Clean(dir) {
		return false
	}

	info, err := m.root.Stat(filepath.FromSlash(dir))

	return err == nil && info.IsDir()
}

// named lists the folders whose file of tool declares the name.
func (m *mover) named(tool, name string) []candidate {
	if m.index == nil {
		m.index = map[string][]candidate{}
		m.walk(".", func(file string) {
			if path.Base(file) != tool {
				return
			}

			raw, err := m.read(file, maxForeign)
			if err != nil {
				return
			}

			read, err := parseForeign(tool, Shown(file), raw)
			if err == nil && read.name != "" {
				m.index[read.name] = append(m.index[read.name],
					candidate{dir: path.Dir(file), version: read.version})
			}
		})
	}

	return m.index[name]
}

// depend gives the label of a dependency that a folder gives, or notes it and gives nothing.
func (m *mover) depend(user *Package, tool string, dep foreignDep) (string, error) {
	switch {
	case dep.path != "":
		dir := path.Join(user.Dir, dep.path)
		if path.IsAbs(dep.path) || !pathRE.MatchString(dep.path) ||
			!filepath.IsLocal(filepath.FromSlash(dir)) || !m.inside(dir) {
			m.leftf(
				"%s points at %s, which is not a folder of this repository (upper and lower case "+
					"count), so it was not added",
				Shown(dep.name),
				Shown(dep.path),
			)

			return "", nil
		}

		return m.folderDep(user, dep, dir)
	case dep.repo != "":
		m.bare(Bare{Name: dep.name, Want: dep.want, Repo: RepoName(dep.repo)})

		return "", nil
	default:
		return m.namedDep(user, tool, dep)
	}
}

// namedDep takes a folder only where its own name and version are what the user asks for.
func (m *mover) namedDep(user *Package, tool string, dep foreignDep) (string, error) {
	var found, other []string

	for _, one := range m.named(tool, dep.name) {
		if Satisfies(one.version, dep.want) {
			found = append(found, one.dir)
		} else {
			other = append(other, Shown(one.dir)+" has "+Shown(one.version))
		}
	}

	switch {
	case len(found) > 1:
		m.leftf("%s is the name in %s, so none of them was picked", Shown(dep.name),
			Shown(strings.Join(found, " and ")))
	case len(found) == 1 && pathRE.MatchString(found[0]) && m.inside(found[0]):
		return m.folderDep(user, dep, found[0])
	case len(other) > 0:
		m.leftf("%s %s was not added: %s, which is not in that range", Shown(dep.name),
			Shown(dep.want), other[0])
	default:
		m.bare(Bare{Name: dep.name, Want: dep.want, Repo: ""})
	}

	return "", nil
}

func (m *mover) folderDep(user *Package, dep foreignDep, dir string) (string, error) {
	tool := m.toolIn(dir)

	switch {
	case m.open[dir]:
		m.leftf("%s and %s depend on each other, so one direction was left out", Shown(user.Dir),
			Shown(dir))

		return "", nil
	case tool == "":
		m.leftf("%s: %s has no %s or %s, so it was not added", Shown(dep.name), Shown(dir),
			MaracaFile, CargoFile)

		return "", nil
	case m.loaded[dir] == nil && len(m.loaded)+len(m.open) >= maxPackages:
		m.leftf("%s was not added: rtly takes over at most %d folders at once", Shown(dep.name),
			maxPackages)

		return "", nil
	default:
	}

	pkg, err := m.load(dir, tool)
	if errors.Is(err, ErrForeign) {
		m.leftf("%s, so %s was not added",
			strings.TrimPrefix(err.Error(), ErrForeign.Error()+": "), Shown(dep.name))

		return "", nil
	}

	if err != nil {
		return "", err
	}

	return m.library(user, pkg, dep), nil
}

// library gives the label of the library in pkg that dep means.
func (m *mover) library(user, pkg *Package, dep foreignDep) string {
	wanted := strings.ReplaceAll(dep.name, "-", "_")

	for _, crate := range pkg.Crates {
		if crate.Binary || crate.Name != wanted && len(pkg.Crates) > 1 {
			continue
		}

		pkg.Want = dep.want

		if !slices.Contains(user.needs, pkg) {
			user.needs = append(user.needs, pkg)
		}

		if crate.Name != wanted {
			m.leftf("%s is called %s in %s: check the use lines", Shown(dep.name), crate.Name,
				Shown(pkg.Dir))
		}

		return "@" + pkg.Module + "//" + strings.TrimPrefix(crate.Path, ".") + ":" + crate.Name
	}

	m.leftf("%s: %s has no library of that name, so it was not added", Shown(dep.name),
		Shown(pkg.Dir))

	return ""
}

// closure lists every folder package below pkg: only the root module's overrides count.
func closure(pkg *Package) []*Package {
	var out []*Package

	var add func(one *Package)

	add = func(one *Package) {
		for _, next := range one.needs {
			if !slices.Contains(out, next) {
				out = append(out, next)
				add(next)
			}
		}
	}
	add(pkg)
	slices.SortFunc(out, func(a, b *Package) int { return strings.Compare(a.Module, b.Module) })

	return out
}

func moduleText(pkg *Package, below []*Package) string {
	var text strings.Builder

	fmt.Fprintf(&text, "module(name = %q", pkg.Module)

	if pkg.Version != "" {
		fmt.Fprintf(&text, ", version = %q", pkg.Version)
	}

	fmt.Fprintf(&text, ")\n%sbazel_dep(name = \"rattle\")\n", bazel.ModuleHead)

	for _, one := range pkg.needs {
		fmt.Fprintf(&text, "bazel_dep(name = %q)\n", one.Module)
	}

	fmt.Fprintf(
		&text,
		"%s",
		"local_path_override(module_name = \"rattle\", path = \".rtly/rattle\")\n",
	)

	for _, one := range below {
		rel, err := filepath.Rel(filepath.FromSlash(pkg.Dir), filepath.FromSlash(one.Dir))
		if err == nil {
			fmt.Fprintf(&text, "local_path_override(module_name = %q, path = %q)\n", one.Module,
				filepath.ToSlash(rel))
		}
	}

	return text.String()
}

func (m *mover) hasTests(dir string) bool {
	found := false

	m.walk(path.Join(dir, "src"), func(name string) {
		if found || !strings.HasSuffix(name, ".rt") {
			return
		}

		raw, err := m.read(name, maxSourceRead)
		found = err == nil && (strings.Contains(string(raw), "#[test]") ||
			strings.Contains(string(raw), "#[cfg(test)]"))
	})

	return found
}

func (m *mover) buildFile(
	pkg *Package, read *foreign, folder string, crates []wantedCrate, labels map[string]string,
) {
	dir := path.Join(pkg.Dir, folder)
	body := m.buildText(read, dir, crates, labels)

	for _, name := range bazel.BuildNames() {
		file := path.Join(dir, name)

		switch {
		case m.isFile(file):
			if !m.same(file, body) {
				m.leftf("%s was there already and stays as it is", Shown(file))
			}

			return
		case name == buildName && m.has(file):
			m.leftf("%s is in the way, so no build file was written there", Shown(file))

			return
		default:
		}
	}

	pkg.Writes = append(pkg.Writes, Planned{
		Path: path.Join(dir, buildName), Body: body, Append: false,
	})
}

// same tells whether the file holds body, whatever its line ends.
func (m *mover) same(name, body string) bool {
	raw, err := m.read(name, maxSourceRead)

	return err == nil && strings.ReplaceAll(string(raw), "\r\n", "\n") == body
}

func (m *mover) buildText(
	read *foreign, dir string, crates []wantedCrate, labels map[string]string,
) string {
	tests := m.hasTests(dir)

	var rules []string

	for _, one := range crates {
		rule := "rattle_library"
		if one.Binary {
			rule = "rattle_binary"
		}

		rules = append(rules, fmt.Sprintf("%q", rule))
	}

	if tests {
		rules = append(rules, `"rattle_test"`)
	}

	slices.Sort(rules)

	var text strings.Builder

	fmt.Fprintf(&text, "load(\"@rattle//bazel:rules.bzl\", %s)\n",
		strings.Join(slices.Compact(rules), ", "))

	for _, one := range crates {
		ruleText(&text, &one, m.labelsOf(read, one.deps, labels))
	}

	if tests {
		testText(&text, crates)
	}

	return text.String()
}

func ruleText(text *strings.Builder, crate *wantedCrate, deps []string) {
	rule := "rattle_library"
	if crate.Binary {
		rule = "rattle_binary"
	}

	fmt.Fprintf(text, "\n%s(\n    name = %q,\n    deps = [\n", rule, crate.Name)

	for _, dep := range deps {
		fmt.Fprintf(text, "        %q,\n", dep)
	}

	fmt.Fprintf(text, "%s", "    ],\n")

	if !crate.Binary {
		fmt.Fprintf(text, "%s", "    visibility = [\"//visibility:public\"],\n")
	}

	fmt.Fprintf(text, "%s", ")\n")
}

// testText tests the library of a folder, or else its program.
func testText(text *strings.Builder, crates []wantedCrate) {
	tested := crates[0]
	for _, one := range crates {
		if !one.Binary {
			tested = one

			break
		}
	}

	name := tested.Name + "_test"
	if slices.ContainsFunc(crates, func(one wantedCrate) bool { return one.Name == name }) {
		name = tested.Name + "_unit_test"
	}

	fmt.Fprintf(text,
		"\nrattle_test(\n    name = %q,\n    size = \"small\",\n    crate = %q,\n)\n",
		name, ":"+tested.Name)
}

// smallFiles plans what a module needs beside its build files, never over what is there.
func (m *mover) smallFiles(pkg *Package, module string) {
	for _, one := range []struct{ name, body string }{
		{moduleName, module},
		{".bazelrc", bazel.TestOutput},
		{bazel.IgnoreFile, ignoredDir + "\n"},
		{".bazelversion", claims.BazelVersion + "\n"},
		{gitignore, bazel.GitIgnore},
	} {
		full := path.Join(pkg.Dir, one.name)

		switch {
		case !m.has(full):
			pkg.Writes = append(pkg.Writes, Planned{Path: full, Body: one.body, Append: false})
		case !m.isFile(full):
			m.leftf("%s is in the way, so %s was not written", Shown(full), one.name)
		case one.name == gitignore:
			m.ignore(pkg, full)
		default:
		}
	}
}

// ignore adds .rtly to a .gitignore that is a plain file.
func (m *mover) ignore(pkg *Package, name string) {
	info, err := m.root.Lstat(filepath.FromSlash(name))
	if err != nil || !info.Mode().IsRegular() {
		return
	}

	raw, err := m.read(name, maxSourceRead)
	if err != nil {
		return
	}

	for line := range strings.Lines(string(raw)) {
		if strings.Trim(line, "/ \r\n") == ignoredDir {
			return
		}
	}

	body := ignoredDir + "/\n"
	if len(raw) > 0 && !strings.HasSuffix(string(raw), "\n") {
		body = "\n" + body
	}

	pkg.Writes = append(pkg.Writes, Planned{Path: name, Body: body, Append: true})
}

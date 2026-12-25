package bazel

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/starlark"
)

// Unnamed is a listed package that no file is sure to use. Where it may be used all the same,
// File is the file that keeps it and Why says what is wrong with that file.
type Unnamed struct{ Package, File, Why string }

const (
	whyMade   = "makes labels in code"
	whyNamed  = "names it"
	whyUnread = "cannot be read"
	whyAway   = "points to a folder that cannot be told"
	whyBare   = "is not installed, so what it needs is unknown: run rtly fetch"
)

const (
	leavesNamed = "names %s, which would leave with it"
	leavesMade  = "makes labels in code that may name %s, which would leave with it"
)

var (
	// A module name that code finishes, as "rtly_" + name or rtly_${NAME} do, and the rest of the word.
	halfName = regexp.MustCompile(`(\brtly_[\w.-]*)(?:[$%{*]|["']\s*\+)([^\s"'\x60]*)`)
	// The end of a release asset such as rtly_${OS}.tar.gz, which is no module.
	assetEnd = regexp.MustCompile(
		`\.(?:tar\.(?:gz|xz|bz2|zst)|tgz|zip|exe|deb|rpm|msi)(?:[^\w./]|$)`,
	)
	rcNote = regexp.MustCompile(`(?m)^[ \t]*#.*$`)
)

type candidate struct {
	named    *regexp.Regexp
	got      Unnamed
	module   string
	repo     string
	usedBy   string
	declared bool
	needed   bool
}

// Idle lists the packages of MODULE.bazel that no file of the project is sure to use.
func Idle(dir string, file lock.File) ([]Unnamed, error) {
	raw, err := os.ReadFile(filepath.Join(dir, moduleFile)) //nolint:gosec // the project folder
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, fmt.Errorf("read %s: %w", moduleFile, err)
	}

	full, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("find the project: %w", err)
	}

	top, err := os.Stat(full)
	if err != nil {
		return nil, fmt.Errorf("find the project: %w", err)
	}

	found := candidates(string(raw), file)
	scan := search{dir: full, top: top, found: found, seen: map[string]bool{}}
	scan.folder(full, nil)

	var idle []*candidate

	for _, one := range found {
		if one.declared && one.usedBy == "" {
			idle = append(idle, one)
		}
	}

	err = holdDependencies(dir, found, idle)
	if err != nil {
		return nil, err
	}

	var out []Unnamed

	for _, one := range slices.DeleteFunc(idle, needed) {
		out = append(out, one.got)
	}

	slices.SortFunc(out, func(a, b Unnamed) int { return cmp.Compare(a.Package, b.Package) })

	return out, nil
}

// candidates has every locked package, since removing one may take others with it.
func candidates(module string, file lock.File) []*candidate {
	repos := map[string]string{}

	for _, call := range depCall.FindAllStringSubmatch(starlark.Uncommented(module), -1) {
		name := nameOf(call[1])
		repos[name] = cmp.Or(attributes(call[1])["repo_name"], name)
	}

	out := make([]*candidate, 0, len(file.Packages))

	for _, pkg := range file.Packages {
		name := pkg.ModuleName()
		repo, declared := repos[name]
		repo = cmp.Or(repo, name)
		pattern := `(?:\b` + regexp.QuoteMeta(name) + `|@` + regexp.QuoteMeta(repo) + `)\b`

		out = append(out, &candidate{
			named:    regexp.MustCompile(pattern),
			got:      Unnamed{Package: pkg.Name, File: "", Why: ""},
			module:   name,
			repo:     repo,
			usedBy:   "",
			declared: declared,
			needed:   false,
		})
	}

	return out
}

// holdDependencies keeps each idle package whose removal would take a named one with it,
// and marks those that another package needs anyway.
func holdDependencies(dir string, all, idle []*candidate) error {
	if !slices.ContainsFunc(idle, free) {
		return nil
	}

	got, err := graph.Load(dir)
	if err != nil {
		return fmt.Errorf("read the dependencies: %w", err)
	}

	for _, name := range slices.Sorted(maps.Keys(got.Nodes)) {
		if !got.Nodes[name].Installed {
			for _, one := range idle {
				one.keep(name, whyBare)
			}
		}
	}

	for held := true; held; {
		held = false

		for _, gone := range leaving(got, all, idle) {
			held = hold(got, idle, gone) || held
		}
	}

	markNeeded(got, idle)

	return nil
}

func free(one *candidate) bool { return one.got.File == "" }

func needed(one *candidate) bool { return one.needed }

func markNeeded(got graph.Graph, idle []*candidate) {
	kept := keptWithout(got, idle)

	for _, one := range idle {
		one.needed = free(one) && kept[one.got.Package]
	}
}

// keptWithout has what stays once the free idle packages are no longer roots.
func keptWithout(got graph.Graph, idle []*candidate) map[string]bool {
	removed := map[string]bool{}

	for _, one := range idle {
		removed[one.got.Package] = free(one)
	}

	return got.Under(slices.DeleteFunc(
		slices.Clone(got.Roots),
		func(root string) bool { return removed[root] },
	)...)
}

// leaving lists the packages that a file may use and that go when the free idle ones do.
func leaving(got graph.Graph, all, idle []*candidate) []*candidate {
	kept := keptWithout(got, idle)

	return slices.DeleteFunc(slices.Clone(all), func(one *candidate) bool {
		return kept[one.got.Package] || one.usedBy == "" && free(one)
	})
}

// hold keeps the free idle packages that lead to gone, or all of them when none does.
func hold(got graph.Graph, idle []*candidate, gone *candidate) bool {
	file, why := gone.usedBy, leavesNamed

	switch {
	case file != "":
	case gone.got.Why == whyNamed:
		file = gone.got.File
	case gone.got.Why == whyMade:
		file, why = gone.got.File, leavesMade
	default:
		return false
	}

	leads := slices.DeleteFunc(slices.Clone(idle), func(one *candidate) bool {
		return !free(one) || !got.Under(one.got.Package)[gone.got.Package]
	})
	if len(leads) == 0 {
		leads = slices.DeleteFunc(
			slices.Clone(idle),
			func(one *candidate) bool { return !free(one) },
		)
	}

	for _, one := range leads {
		one.keep(file, fmt.Sprintf(why, gone.got.Package))
	}

	return len(leads) > 0
}

// search reads every file of the project, those of nested modules and behind links too,
// and the places outside that the project points at.
type search struct {
	top   os.FileInfo
	seen  map[string]bool
	dir   string
	found []*candidate
}

func (s *search) folder(full string, above []os.FileInfo) {
	info, err := os.Stat(full) //nolint:gosec // a place the project points at
	if err != nil {
		s.unread(full)

		return
	}

	if slices.ContainsFunc(above, func(one os.FileInfo) bool { return os.SameFile(one, info) }) {
		return
	}

	entries, err := os.ReadDir(full)
	if err != nil {
		s.unread(full)

		return
	}

	for _, entry := range entries {
		s.entry(filepath.Join(full, entry.Name()), append(above, info))
	}
}

func (s *search) entry(full string, above []os.FileInfo) {
	if ownFile(s.shown(full)) || OutputLink(full) {
		return
	}

	info, err := os.Stat(full) //nolint:gosec // a place the project points at

	switch {
	case err != nil:
		s.unread(full)
	case info.IsDir():
		s.folder(full, above)
	case info.Mode().IsRegular():
		s.read(full, filepath.Dir(full), strings.HasSuffix(full, "bazelrc"))
	default:
	}
}

// inside tells whether full is written as a path below the project folder.
func (s *search) inside(full string) bool {
	rel, err := filepath.Rel(s.dir, full)

	return err == nil && filepath.IsLocal(rel)
}

func (s *search) shown(full string) string {
	rel, err := filepath.Rel(s.dir, full)
	if err == nil && filepath.IsLocal(rel) {
		return filepath.ToSlash(rel)
	}

	return filepath.ToSlash(full)
}

// ownFile tells whether rtly, Bazel or git keep path and list every package there.
func ownFile(path string) bool {
	base := filepath.Base(path)

	return slices.Contains([]string{".git", toolDir, lock.FileName, moduleFile + ".lock"}, base) ||
		path == "vendor/rtly"
}

// OutputLink tells the links such as bazel-bin, which lead to what Bazel built.
func OutputLink(path string) bool {
	target, err := os.Readlink(path)

	return err == nil && strings.Contains(filepath.ToSlash(target), "/execroot/")
}

func (s *search) unread(full string) {
	s.keepAll(s.shown(full), whyUnread)
}

func (s *search) keepAll(file, why string) {
	for _, one := range s.found {
		one.keep(file, why)
	}
}

func (c *candidate) keep(file, why string) {
	if c.got.File == "" {
		c.got.File, c.got.Why = file, why
	}
}

// read judges the file at full. An rc file's imports start from the module that holds from.
func (s *search) read(full, from string, isRC bool) {
	if s.shown(full) == localRC {
		return
	}

	raw, err := os.ReadFile(full) //nolint:gosec // a file the project points at
	if err != nil {
		s.unread(full)

		return
	}

	file := parsed(s.shown(full), string(raw), isRC)

	for _, one := range s.found {
		one.judge(&file)
	}

	switch {
	case isRC:
		s.imports(file.text, s.home(from))
	case isModule(filepath.Base(full)):
		s.localFolders(&file, s.home(filepath.Dir(full)))
	default:
	}
}

// source is a file of the project as Bazel reads it, without its comments.
type source struct {
	path   string
	text   string
	words  []string
	halves [][]string
	bazel  bool
}

func parsed(path, text string, isRC bool) source {
	// UTF-16 text reads as its ASCII once the zero bytes are gone.
	out := source{
		path: path, text: strings.ReplaceAll(text, "\x00", ""),
		words: nil, halves: nil, bazel: false,
	}

	switch {
	case isRC:
		out.text, out.bazel = rcNote.ReplaceAllString(out.text, ""), true
	case isStarlark(filepath.Base(path)):
		out.text = starlark.Lexeme.ReplaceAllStringFunc(out.text, func(token string) string {
			if strings.HasPrefix(token, "#") {
				return ""
			}

			return token
		})
		out.words, out.bazel = tokens(out.text), true
	default:
	}

	// The plain search spares a large data file the slow pattern.
	if strings.Contains(out.text, "rtly_") {
		out.halves = slices.DeleteFunc(halfName.FindAllStringSubmatch(out.text, -1), isAsset)
	}

	return out
}

func (c *candidate) judge(file *source) {
	text := file.text
	if file.path == moduleFile {
		text = withoutDep(text, c.module)
	}

	named := (strings.Contains(text, c.module) || strings.Contains(text, "@"+c.repo)) &&
		c.named.MatchString(text)

	switch {
	case named && file.bazel:
		c.usedBy = cmp.Or(c.usedBy, file.path)
	case named:
		c.keep(file.path, whyNamed)
	case made(file.words, c.repo) || slices.ContainsFunc(file.halves, func(half []string) bool {
		return strings.HasPrefix(c.module, half[1])
	}):
		c.keep(file.path, whyMade)
	default:
	}
}

func isAsset(half []string) bool {
	return !strings.Contains(half[2], "//") && assetEnd.MatchString(half[2])
}

func isStarlark(name string) bool {
	return slices.Contains([]string{"BUILD", workspaceFile}, name) ||
		slices.ContainsFunc(
			[]string{".BUILD", ".bazel", ".bzl", ".scl", ".bzlmod"},
			func(end string) bool { return strings.HasSuffix(name, end) },
		)
}

// withoutDep drops the bazel_dep of module, which declares it and is no use of it.
func withoutDep(text, module string) string {
	return depCall.ReplaceAllStringFunc(text, func(call string) string {
		if nameOf(call) == module {
			return ""
		}

		return call
	})
}

// made tells whether a label of words may be finished by code into one of repo.
func made(words []string, repo string) bool {
	for index, word := range words {
		label, external := strings.CutPrefix(unquoted(word), "@")
		if !external {
			continue
		}

		head, _, whole := strings.Cut(strings.TrimPrefix(label, "@"), "//")
		joined := index+1 < len(words) && words[index+1] == "+"

		if mayBecome(strings.TrimRight(head, "+~"), repo, whole, joined) {
			return true
		}
	}

	return false
}

// mayBecome tells whether code may finish head, the repo part of a label, into repo.
func mayBecome(head, repo string, whole, joined bool) bool {
	if cut := strings.IndexAny(head, "%{"); cut >= 0 {
		return strings.HasPrefix(repo, head[:cut])
	}

	return !whole && strings.HasPrefix(repo, head) &&
		(head == "" || strings.HasSuffix(head, "_") || joined)
}

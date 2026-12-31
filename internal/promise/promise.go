// Package promise compares what two source trees of one package state.
package promise

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/ide"
)

const (
	stated   = "stated"
	added    = "new property "
	requires = "requires"
	srcDir   = "src"
	lemmas   = "lemmas"
)

var (
	ErrTooMany = errors.New("too many promises to compare")
	ErrUnread  = errors.New("not all of the source can be read, so no promises were compared")
)

type Impact struct {
	Function  string
	Lost, New []string
	Call      ide.Ref
}

// Function is one function of a source tree, under the name that its claims cover.
type Function struct {
	Covers, File, Text string
	Item               ide.Item
}

type Source struct {
	Functions []Function
	Claims    diff.Claims
}

// Read reads all of a package's source, or says why it could not.
func Read(fsys fs.FS, crate string) (*Source, error) {
	out := &Source{
		Claims: diff.Claims{
			Properties:      nil,
			UnprovedModules: nil,
			Functions:       nil,
			Axioms:          0,
			Holes:           0,
		},
		Functions: nil,
	}

	_, lib := fs.Stat(fsys, "src/lib.rt")
	_, main := fs.Stat(fsys, "src/main.rt")

	if lib != nil && main != nil {
		return nil, ErrUnread
	}

	for _, dir := range []string{srcDir, lemmas} {
		err := out.walk(fsys, crate, dir)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnread, err)
		}
	}

	props := claims.SourcePropertiesFS(fsys, ".", crate, nil, nil)
	if len(props) > claims.MaxProperties {
		return nil, ErrTooMany
	}

	for index := range props {
		one := &props[index]
		out.Claims.Properties = append(out.Claims.Properties, diff.Property{
			Name: one.Name, Status: stated, Says: "", Scope: "",
			Covers: one.Covers, Statement: one.Statement,
		})
	}

	return out, nil
}

func (s *Source) walk(fsys fs.FS, crate, dir string) error {
	err := fs.WalkDir(fsys, dir, func(name string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && name == lemmas {
			return fs.SkipDir
		}

		if err != nil {
			return err
		}

		ext := path.Ext(name)
		if entry.IsDir() || ext != ".rt" && ext != ".antt" {
			return nil
		}

		return s.file(fsys, crate, name)
	})
	if err != nil {
		return fmt.Errorf("walk %s: %w", dir, err)
	}

	return nil
}

func (s *Source) file(fsys fs.FS, crate, name string) error {
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}

	read := ide.Read(name, string(raw))
	if len(read.Broken) > 0 {
		return fmt.Errorf("%w: %s", ErrUnread, name)
	}

	for index := range read.Items {
		item := &read.Items[index]
		if item.Kind == ide.Func && !item.Test && strings.HasPrefix(name, srcDir+"/") {
			s.Functions = append(s.Functions, Function{
				Covers: Covers(crate, name, item), File: name, Text: read.Text, Item: *item,
			})
		}
	}

	return nil
}

// Covers is what claims call a function of the file at this slash path below the package.
func Covers(crate, name string, item *ide.Item) string {
	module := strings.TrimSuffix(strings.TrimPrefix(name, srcDir+"/"), path.Ext(name))
	if module == "lib" || module == "main" {
		module = ""
	}

	module = strings.TrimSuffix(strings.TrimSuffix(module, "/mod"), "/lib")

	within := item.Path
	if item.Container != "" {
		within = strings.Replace(within, item.Container+"::", "", 1)
	}

	parts := []string{crate}
	if module != "" {
		parts = append(parts, strings.Split(module, "/")...)
	}

	return strings.Join(append(parts, within), "::")
}

// Own is what changed in what the package states, from before to now.
func Own(before, now fs.FS, crate string) ([]diff.Change, error) {
	old, err := Read(before, crate)
	if err != nil {
		return nil, err
	}

	fresh, err := Read(now, crate)
	if err != nil {
		return nil, err
	}

	return Compare(old, fresh), nil
}

// Compare keeps the dropped, changed and new promises. A moved one is none of these.
func Compare(before, now *Source) []diff.Change {
	after := before.Claims
	after.Properties = align(before.Claims.Properties, now.Claims.Properties)

	covers := map[string]string{}
	for index := range after.Properties {
		covers[after.Properties[index].Name] = after.Properties[index].Covers
	}

	out := make([]diff.Change, 0, len(after.Properties))

	for _, change := range diff.Compare(&before.Claims, &after) {
		switch {
		case change.Weaker:
		case strings.HasPrefix(change.Text, added):
			change.Covers = covers[change.Name]
		default:
			continue
		}

		out = append(out, change)
	}

	return out
}

// align gives each promise of now the name and function it had before, found by what it states,
// so that a moved or renumbered one reads as the same.
func align(before, now []diff.Property) []diff.Property {
	out := slices.Clone(now)
	used := make([]bool, len(before))
	done := make([]bool, len(out))
	pair := func(key func(*diff.Property) string) {
		open := map[string][]int{}

		for index := range before {
			if !used[index] {
				mark := key(&before[index])
				open[mark] = append(open[mark], index)
			}
		}

		for index := range out {
			mark := key(&out[index])
			if done[index] || len(open[mark]) == 0 {
				continue
			}

			old := open[mark][0]
			open[mark] = open[mark][1:]
			used[old], done[index] = true, true
			out[index].Name, out[index].Covers = before[old].Name, before[old].Covers
		}
	}

	pair(func(one *diff.Property) string { return one.Covers + "\x00" + one.Statement })
	pair(func(one *diff.Property) string { return short(one.Covers) + "\x00" + one.Statement })
	// A promise that kept its name was reworded.
	pair(func(one *diff.Property) string { return one.Name })

	taken := map[string]bool{}
	for index := range before {
		taken[before[index].Name] = true
	}

	for index := range out {
		if !done[index] && taken[out[index].Name] {
			out[index].Name += " (new)"
		}
	}

	return out
}

func short(covers string) string { return covers[strings.LastIndex(covers, ":")+1:] }

// Update is what each of the project's calls into the package loses or newly has to meet.
func Update(now *ide.Snapshot, name string, before, after fs.FS) ([]Impact, error) {
	crate := strings.ReplaceAll(path.Base(name), "-", "_")

	old, err := Read(before, crate)
	if err != nil {
		return nil, err
	}

	fresh, err := Read(after, crate)
	if err != nil {
		return nil, err
	}

	lost := dropped(old, fresh)
	met := conditions(old)
	demanded := conditions(fresh)

	var out []Impact

	for covers := range met {
		var fresher []string

		for _, one := range demanded[covers] {
			if !slices.Contains(met[covers], one) {
				fresher = append(fresher, one)
			}
		}

		if len(lost[covers]) > 0 || len(fresher) > 0 {
			out = append(out, calls(now, name, crate, covers, lost[covers], fresher)...)
		}
	}

	slices.SortFunc(out, func(one, other Impact) int {
		return cmp.Or(
			cmp.Compare(one.Call.File, other.Call.File),
			cmp.Compare(one.Call.At.Start, other.Call.At.Start),
			cmp.Compare(one.Function, other.Function),
		)
	})

	return out, nil
}

// Reworded says whether a change is of the text of a promise, which may or may not be weaker.
func Reworded(change *diff.Change) bool {
	return strings.Contains(change.Text, "check it is not weaker")
}

func dropped(old, fresh *Source) map[string][]string {
	out := map[string][]string{}

	for _, change := range Compare(old, fresh) {
		if !change.Weaker {
			continue
		}

		said := change.Name
		if Reworded(&change) {
			said += ": changed, check it is not weaker"
		}

		out[change.Covers] = append(out[change.Covers], said)
	}

	return out
}

// conditions has every function, with what it requires.
func conditions(source *Source) map[string][]string {
	out := map[string][]string{}

	for index := range source.Functions {
		one := &source.Functions[index]
		list := out[one.Covers]

		for _, clause := range one.Item.Clauses {
			if clause.Kind == requires {
				list = append(list, clause.Text)
			}
		}

		out[one.Covers] = list
	}

	return out
}

func calls(now *ide.Snapshot, name, crate, covers string, lost, fresh []string) []Impact {
	var out []Impact

	wanted := short(covers)

	found := now.Symbols(wanted, 0)

	for index := range found {
		target := &found[index]
		_, below, installed := strings.Cut(
			strings.ReplaceAll(target.File, "\\", "/"),
			"/"+target.Version+"/",
		)

		if target.Package != name || target.Item.Name != wanted || !installed ||
			Covers(crate, below, &target.Item) != covers {
			continue
		}

		callers := now.Callers(*target)
		for at := range callers {
			if call := &callers[at]; call.From.Package == "" {
				out = append(out, Impact{
					Function: covers, Lost: lost, New: fresh,
					Call: ide.Ref{
						File: call.From.File, At: call.At, Sure: target.Sure,
						InContract: false, InProof: false,
					},
				})
			}
		}
	}

	return out
}

package record

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/promise"
)

// The kinds of what a project trusts without proof.
const (
	KindAxiom = "axiom"
	KindHole  = "hole"
)

// What is said to be stated by the source. Nothing here was checked by a compiler.
const stated = "stated"

// Stated is one contract clause, definition or lemma statement as the source states it.
type Stated struct {
	// Name is unique in the project, and Covers the function or lemma it is about.
	Name, Covers string
	// Statement is what is compared, and Shown what the source says.
	Statement, Shown string
	File             string
	Line             int
}

// Trusted is an axiom or a hole, which nothing proves.
type Trusted struct {
	Kind, File, Name string
	Statement, Shown string
	Line             int
}

// State is what a project states and trusts at one time.
type State struct {
	At      time.Time
	Stated  []Stated
	Trusted []Trusted
	// Unread are the files that could not be read whole.
	Unread []string
}

// Difference is one change since the reviewed state.
type Difference struct {
	Text string
	// Was and Now are the source, empty on the side that has none.
	Was, Now string
	File     string
	Line     int
	// Weaker is set only where internal/diff says so.
	Weaker bool
}

// Read takes the state of the sources, which are keyed by their slash paths.
func Read(sources map[string]string) State {
	out := State{At: time.Time{}, Stated: nil, Trusted: nil, Unread: nil}

	for _, name := range slices.Sorted(maps.Keys(sources)) {
		file := ide.Read(name, sources[name])
		if len(file.Broken) > 0 {
			out.Unread = append(out.Unread, name)
		}

		if file.Lang == ide.AnTT {
			out.antt(file)
		} else {
			out.rattle(file)
		}
	}

	return out
}

func lineAt(text string, offset int) int { return 1 + strings.Count(text[:offset], "\n") }

func shown(text string) string { return strings.Join(strings.Fields(text), " ") }

func (s *State) rattle(file *ide.File) {
	// Items of one path are numbered together, so that every name is used once.
	seen := map[string]int{}

	for index := range file.Items {
		item := &file.Items[index]
		if item.Test {
			continue
		}

		covers := file.Path + "::" + item.Path
		add := func(kind, given, statement, source string, offset int) {
			if given == "" {
				seen[covers+" "+kind]++
				given = fmt.Sprintf("#%d", seen[covers+" "+kind])
			}

			s.Stated = append(s.Stated, Stated{
				Name: covers + " " + kind + " " + given, Covers: covers, Statement: statement,
				Shown: shown(source), File: file.Path, Line: lineAt(file.Text, offset),
			})
		}

		for _, mark := range marks(file.Text[item.Whole.Start:item.At.Start]) {
			add(mark, "", mark, mark, item.At.Start)
		}

		for _, clause := range item.Clauses {
			add(clause.Kind, clause.Name, canon(clause.Text, false), clause.Text, clause.At.Start)
		}

		if item.Kind == ide.Spec {
			whole := file.Text[item.Whole.Start:item.Whole.End]
			add("definition", "", canon(whole, false), whole, item.At.Start)
		}
	}

	for _, hole := range file.Holes {
		name := ""
		if item := file.Enclosing(hole.Start); item != nil {
			name = item.Path
		}

		s.trust(KindHole, file, name, file.Text[hole.Start:hole.End], hole.Start)
	}
}

// marks are the promises that stand before a function as a word of their own.
func marks(head string) []string {
	var out []string

	for _, one := range scan(head, false) {
		if said := head[one.start:one.end]; one.class == word &&
			(said == "total" || said == "never_panics") {
			out = append(out, said)
		}
	}

	return out
}

func (s *State) antt(file *ide.File) {
	for _, axiom := range file.Axioms() {
		name := file.Text[axiom.Start:axiom.End]
		source := name

		if item := file.Enclosing(axiom.Start); item != nil {
			source = file.Text[item.Whole.Start:item.Whole.End]
		}

		s.trust(KindAxiom, file, name, source, axiom.Start)
	}

	for _, hole := range file.OpenProofs() {
		name := ""
		if item := file.Enclosing(hole.Start); item != nil {
			name = item.Path
		}

		s.trust(KindHole, file, name, file.Text[hole.Start:hole.End], hole.Start)
	}

	for index := range file.Items {
		item := &file.Items[index]
		if item.Kind != ide.Lemma || !item.Public {
			continue
		}

		covers := file.Path + "::" + item.Path
		s.Stated = append(s.Stated, Stated{
			Name: covers + " lemma", Covers: covers, Statement: canon(item.Signature, true),
			Shown: shown(item.Signature), File: file.Path, Line: lineAt(file.Text, item.At.Start),
		})
	}
}

func (s *State) trust(kind string, file *ide.File, name, source string, offset int) {
	s.Trusted = append(s.Trusted, Trusted{
		Kind: kind, File: file.Path, Name: name,
		Statement: canon(source, file.Lang == ide.AnTT), Shown: shown(source),
		Line: lineAt(file.Text, offset),
	})
}

// Compare says what changed from the reviewed state to now.
func Compare(before, now *State) []Difference {
	out := compareStated(before.Stated, now.Stated)
	out = append(out, compareTrusted(before.Trusted, now.Trusted)...)

	for _, name := range now.Unread {
		out = append(out, Difference{
			Text: name + ": could not be read whole, so a change may be missing here",
			Was:  "", Now: "", File: name, Line: 1, Weaker: false,
		})
	}

	return out
}

func claimsOf(list []Stated) *promise.Source {
	props := make([]diff.Property, 0, len(list))
	for index := range list {
		props = append(props, diff.Property{
			Name: list[index].Name, Status: stated, Says: "", Scope: "",
			Covers: list[index].Covers, Statement: list[index].Statement,
		})
	}

	return &promise.Source{
		Functions: nil,
		Claims: diff.Claims{
			Properties: props, UnprovedModules: nil, Functions: nil, Axioms: 0, Holes: 0,
		},
	}
}

func byName(list []Stated) map[string]*Stated {
	out := make(map[string]*Stated, len(list))
	for index := range list {
		out[list[index].Name] = &list[index]
	}

	return out
}

func compareStated(before, now []Stated) []Difference {
	olds, news := byName(before), byName(now)
	changes := promise.Compare(claimsOf(before), claimsOf(now))
	out := make([]Difference, 0, len(changes))

	for _, change := range changes {
		// The statements follow the first line, as compared. Was and Now have them as written.
		head, _, _ := strings.Cut(change.Text, "\n")
		one := Difference{Text: head, Was: "", Now: "", File: "", Line: 0, Weaker: change.Weaker}

		// A new promise whose name was taken is marked so by internal/promise.
		name := strings.TrimSuffix(change.Name, " (new)")

		if old := olds[name]; old != nil {
			one.Was, one.File, one.Line = old.Shown, old.File, old.Line
		}

		if current := news[name]; current != nil {
			one.Now, one.File, one.Line = current.Shown, current.File, current.Line
		}

		if !change.Weaker {
			one.Text = name + ": added"
		}

		out = append(out, one)
	}

	return out
}

type trustKey struct{ kind, file, name string }

func grouped(list []Trusted) map[trustKey][]Trusted {
	out := map[trustKey][]Trusted{}

	for index := range list {
		key := trustKey{kind: list[index].Kind, file: list[index].File, name: list[index].Name}
		out[key] = append(out[key], list[index])
	}

	return out
}

// unmatched are those of list that state nothing one of other states.
func unmatched(list, other []Trusted) []Trusted {
	left := map[string]int{}
	for index := range other {
		left[other[index].Statement]++
	}

	var out []Trusted

	for index := range list {
		if left[list[index].Statement] > 0 {
			left[list[index].Statement]--

			continue
		}

		out = append(out, list[index])
	}

	return out
}

func compareTrusted(before, now []Trusted) []Difference {
	olds, news := grouped(before), grouped(now)
	keys := slices.Collect(maps.Keys(olds))

	for key := range news {
		if olds[key] == nil {
			keys = append(keys, key)
		}
	}

	slices.SortFunc(keys, func(one, other trustKey) int {
		return strings.Compare(
			one.file+"\x00"+one.kind+"\x00"+one.name,
			other.file+"\x00"+other.kind+"\x00"+other.name,
		)
	})

	var out []Difference

	for _, key := range keys {
		gone, came := unmatched(olds[key], news[key]), unmatched(news[key], olds[key])
		about := strings.TrimSpace(key.kind+" "+key.name) + " in " + key.file

		for index := range max(len(gone), len(came)) {
			one := Difference{
				Text: "", Was: "", Now: "", File: key.file, Line: 1, Weaker: false,
			}

			if index < len(gone) {
				one.Text, one.Was, one.Line = about+": gone", gone[index].Shown, gone[index].Line
			}

			if index < len(came) {
				one.Text, one.Now, one.Line = about+": new", came[index].Shown, came[index].Line
			}

			if one.Was != "" && one.Now != "" {
				one.Text = about + ": changed"
			}

			out = append(out, one)
		}
	}

	return out
}

// Sum names the text of a protected file, whatever its line ends.
func Sum(text string) string {
	sum := sha256.Sum256([]byte(strings.ReplaceAll(text, "\r\n", "\n")))

	return hex.EncodeToString(sum[:])
}

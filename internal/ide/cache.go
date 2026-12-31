package ide

import (
	"cmp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"weak"
)

// The words of Rattle that more than one place reads.
const (
	kwDefault     = "default"
	kwDyn         = "dyn"
	kwFalse       = "false"
	kwFor         = "for"
	kwFrom        = "from"
	kwImpl        = "impl"
	kwLet         = "let"
	kwMatch       = "match"
	kwMove        = "move"
	kwPub         = "pub"
	kwLemma       = "lemma"
	kwRef         = "ref"
	kwSome        = "Some"
	kwStruct      = "struct"
	kwSuper       = "super"
	kwTrue        = "true"
	kwTrait       = "trait"
	kwUnion       = "union"
	kwWhere       = "where"
	anttExtension = ".antt"
)

// facts is what one reading of one file holds, whatever the other files say.
type facts struct {
	*outline
	words

	file *File
	// named and bound hold the places of sites and binds by the word, bound in the order of
	// their scopes' starts, and reach the furthest end up to each.
	named, bound, reach map[string][]int
	// lambdas holds the reaches of "(λ x. …)" by x, and walked the lexemes read to find them.
	lambdas map[string][]Span
	binds   []binding
	sites   []site
	walked  int
	walk    sync.Once
}

// outline is the declarations of a file, by the places of its items.
type outline struct {
	// paths and names hold every item but the impls, and lower its name in small letters.
	paths, names map[string][]int
	lower        []string
	// member marks the items that a type, trait or impl holds.
	member                 []bool
	holdings               []holding
	impls, modules, macros []int
}

type holding struct {
	items  []int
	holder int
}

func readOutline(file *File) *outline {
	out := &outline{
		paths:    map[string][]int{},
		names:    map[string][]int{},
		lower:    make([]string, len(file.Items)),
		member:   make([]bool, len(file.Items)),
		holdings: nil,
		impls:    nil,
		modules:  nil,
		macros:   nil,
	}

	order := make([]int, len(file.Items))
	for index := range order {
		order[index] = index
	}

	slices.SortStableFunc(order, func(one, other int) int {
		first, second := file.Items[one].Whole, file.Items[other].Whole

		return cmp.Or(first.Start-second.Start, second.End-first.End)
	})

	var open []int

	held := map[int]int{}

	for _, index := range order {
		item := &file.Items[index]
		for len(open) > 0 && file.Items[open[len(open)-1]].Whole.End < item.Whole.End {
			open = open[:len(open)-1]
		}

		out.add(file, index, open, held)
		open = append(open, index)
	}

	return out
}

func (o *outline) add(file *File, index int, open []int, held map[int]int) {
	item := &file.Items[index]
	if item.Kind == Impl {
		o.impls = append(o.impls, index)

		return
	}

	if item.Kind == Module {
		o.modules = append(o.modules, index)
	}

	if item.Kind == Macro {
		o.macros = append(o.macros, index)
	}

	o.paths[item.Path] = append(o.paths[item.Path], index)
	o.names[item.Name] = append(o.names[item.Name], index)
	o.lower[index] = strings.ToLower(item.Name)

	if item.Container == "" || len(open) == 0 {
		return
	}

	holder := open[len(open)-1]
	if file.Items[holder].Kind == Module {
		return
	}

	slot, known := held[holder]
	if !known {
		slot = len(o.holdings)
		held[holder] = slot
		o.holdings = append(o.holdings, holding{items: nil, holder: holder})
	}

	o.holdings[slot].items = append(o.holdings[slot].items, index)
	o.member[index] = true
}

// words are the lexemes of a file that are not comments. pair holds, for a bracket, the place of
// the other one.
type words struct {
	text string
	all  []lexeme
	pair []int
}

type made struct {
	facts            *facts
	outline          *outline
	analysed, listed sync.Once
}

// known holds the facts of the readings still in use, so a new snapshot reads only what changed.
var known sync.Map //nolint:gochecknoglobals // a cache that empties with its readings

func (s *source) entry() *made {
	handle := weak.Make(s)

	held, ok := known.Load(handle)
	if !ok {
		var loaded bool

		held, loaded = known.LoadOrStore(handle,
			&made{facts: nil, outline: nil, analysed: sync.Once{}, listed: sync.Once{}})
		if !loaded {
			runtime.AddCleanup(s, func(gone weak.Pointer[source]) { known.Delete(gone) }, handle)
		}
	}

	entry, _ := held.(*made) //nolint:errcheck,revive // only made is stored

	return entry
}

// outline needs the declarations only, so it costs far less than the facts.
func (s *source) outline() *outline {
	entry := s.entry()
	entry.listed.Do(func() { entry.outline = readOutline(s.parsed()) })

	return entry.outline
}

func (s *source) facts() *facts {
	entry := s.entry()
	entry.analysed.Do(func() { entry.facts = analyse(s.parsed(), s.outline()) })

	return entry.facts
}

func analyse(file *File, listed *outline) *facts {
	out := &facts{
		text:    file.Text,
		all:     nil,
		pair:    nil,
		file:    file,
		binds:   nil,
		sites:   nil,
		named:   map[string][]int{},
		bound:   map[string][]int{},
		reach:   map[string][]int{},
		lambdas: map[string][]Span{},
		walked:  0,
		walk:    sync.Once{},
		outline: listed,
	}

	if file.Lang == AnTT {
		readAnTTFacts(out)
	} else {
		readScopes(out)
	}

	slices.SortStableFunc(out.sites, func(one, other site) int {
		return one.at.Start - other.at.Start
	})

	for index := range out.sites {
		name := out.sites[index].name()
		out.named[name] = append(out.named[name], index)
	}

	return out
}

// site is the word at the offset, or nil.
func (f *facts) site(offset int) *site {
	// Not slices.BinarySearchFunc, which copies a site for each step.
	index := sort.Search(
		len(f.sites),
		func(at int) bool { return f.sites[at].at.Start > offset },
	) - 1
	if index >= 0 && offset < f.sites[index].at.End {
		return &f.sites[index]
	}

	return nil
}

// local is the binding that a name means at the offset, or -1.
func (f *facts) local(name string, offset int) int {
	found, reach := f.bound[name], f.reach[name]
	last := sort.Search(
		len(found),
		func(next int) bool { return f.binds[found[next]].from > offset },
	)

	for place := last - 1; place >= 0 && reach[place] > offset; place-- {
		if offset < f.binds[found[place]].to {
			return found[place]
		}
	}

	return -1
}

func (f *facts) bind(one *binding) {
	f.binds = append(f.binds, *one)
	index := len(f.binds) - 1

	found := f.bound[one.name]
	place := sort.Search(
		len(found),
		func(next int) bool { return f.binds[found[next]].from > one.from },
	)
	found = slices.Insert(found, place, index)
	f.bound[one.name] = found

	reach := slices.Insert(f.reach[one.name], place, 0)
	for ; place < len(found); place++ {
		reach[place] = max(f.binds[found[place]].to, reach[max(place-1, 0)])
	}

	f.reach[one.name] = reach
}

func (w *words) is(pos int) string {
	if pos < 0 || pos >= len(w.all) || w.all[pos].class == literal {
		return ""
	}

	return w.text[w.all[pos].start:w.all[pos].end]
}

func (w *words) isWord(pos int) bool {
	return pos >= 0 && pos < len(w.all) && w.all[pos].class == word
}

func (w *words) start(pos int) int {
	if pos < 0 {
		return 0
	}

	if pos >= len(w.all) {
		return len(w.text)
	}

	return w.all[pos].start
}

func (w *words) stop(pos int) int {
	if pos < 0 {
		return 0
	}

	if pos >= len(w.all) {
		return len(w.text)
	}

	return w.all[pos].end
}

// at is the place of the first lexeme from the offset on.
func (w *words) at(offset int) int {
	pos, _ := slices.BinarySearchFunc(w.all, offset, func(one lexeme, at int) int {
		return one.start - at
	})

	return pos
}

func (w *words) pairUp() {
	w.pair = make([]int, len(w.all))

	var open []int

	for pos := range w.all {
		w.pair[pos] = pos

		switch w.is(pos) {
		case "(", "[", "{":
			w.pair[pos] = len(w.all)
			open = append(open, pos)
		case ")", "]", "}":
			if len(open) > 0 {
				last := open[len(open)-1]
				open = open[:len(open)-1]
				w.pair[last], w.pair[pos] = pos, last
			}
		default:
		}
	}
}

// after is the place behind the bracket group at pos, or the next place.
func (w *words) after(pos int) int {
	switch w.is(pos) {
	case "(", "[", "{":
		return w.pair[pos] + 1
	default:
		return pos + 1
	}
}

// find is the place of the first of the signs outside brackets from pos, or end.
func (w *words) find(pos, end int, signs ...string) int { return w.seek(pos, end, flat, signs) }

// findTyped is find where angle brackets count too.
func (w *words) findTyped(
	pos, end int,
	signs ...string,
) int {
	return w.seek(pos, end, angle, signs)
}

func flat(string) int { return 0 }

func angle(text string) int {
	switch text {
	case "<":
		return 1
	case ">":
		return -1
	default:
		return 0
	}
}

func (w *words) seek(pos, end int, deeper func(string) int, signs []string) int {
	depth := 0

	for pos < end {
		text := w.is(pos)
		if depth <= 0 && slices.Contains(signs, text) {
			return pos
		}

		if text == ")" || text == "]" || text == "}" {
			return pos
		}

		depth += deeper(text)
		pos = w.after(pos)
	}

	return end
}

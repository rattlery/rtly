package ide

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// binding is a name that only a part of one file knows: a local, a parameter or a type parameter.
type binding struct {
	name string
	// steps lead from the type of the origin to the type of the name.
	steps []step
	at    Span
	// from and to are the bytes where the name is known.
	from, to int
	// first and last are the places of the lexemes the type is read from.
	first, last int
	kind        Kind
	mode        mode
}

type mode uint8

const (
	untyped mode = iota
	annotated
	assigned
	iterated
	ownSelf
	ownState
	generic
)

type step struct {
	// path names the variant or struct that is taken apart.
	name  string
	path  []string
	kind  stepKind
	index int
}

type stepKind uint8

const (
	inTuple stepKind = iota
	inVariant
	inField
	inSlice
)

// site is a word that names something.
type site struct {
	// parts is the path that ends in the word. owner is the struct of a field label, or the
	// function that a word of a proof belongs to.
	parts, owner []string
	at           Span
	tok          int
	// bind is the binding the word means, or -1.
	bind   int
	role   role
	called bool
}

type role uint8

const (
	plain role = iota
	member
	label
	declares
	specName
	ofFunction
	recordLabel
)

const recordWord = "record"

func (s *site) name() string { return s.parts[len(s.parts)-1] }

// walker reads the names and the bindings of a Rattle file.
type walker struct {
	*facts

	items map[int]int
	// dots end the binders of a lambda, so the word behind one is no member.
	dots    map[int]bool
	aliases map[string]bool
	open    []int
	skip    []bool
	spare   []string
}

func readScopes(out *facts) {
	out.all = slices.DeleteFunc(lex(out.text), func(one lexeme) bool {
		return one.class == comment
	})
	out.pairUp()

	walk := &walker{
		facts: out, open: nil, items: map[int]int{}, skip: make([]bool, len(out.all)),
		dots: map[int]bool{}, aliases: nil, spare: nil,
	}
	for index := range out.file.Items {
		walk.items[out.file.Items[index].At.Start] = index
	}

	walk.attributes()

	for pos := range out.all {
		walk.binder(pos)
	}

	walk.aliases = walk.specsAliases()
	walk.open = out.openings()
	walk.names()
}

// attributes and the words of contract clauses name nothing.
func (w *walker) attributes() {
	for pos := range w.all {
		if w.is(pos) != "#" {
			continue
		}

		open := pos + 1
		if w.is(open) == "!" {
			open++
		}

		if w.is(open) == "[" {
			for at := open; at < min(w.pair[open], len(w.all)); at++ {
				w.skip[at] = true
			}
		}
	}

	for index := range w.file.Items {
		for _, clause := range w.file.Items[index].Clauses {
			pos := w.at(clause.At.Start)
			w.skip[pos] = true

			if clause.Name != "" {
				w.skip[w.find(pos, len(w.all), clause.Name)] = true
			}
		}
	}
}

func (w *walker) binder(pos int) {
	switch w.is(pos) {
	case "fn":
		w.signature(pos)
	case kwImpl, kwStruct, kwTrait, kwEnum, kwType:
		w.generics(pos)
	case kwLet:
		w.let(pos)
	case kwFor:
		w.loop(pos)
	case kwMatch:
		w.match(pos)
	case "|":
		w.closure(pos)
	default:
		w.proofBinder(pos)
	}
}

// proofBinder binds the names of the proof language in a contract.
func (w *walker) proofBinder(pos int) {
	switch w.is(pos) {
	case "λ":
		w.lambda(pos)
	case "→":
		w.forAll(pos)
	case "↦":
		w.arm(pos)
	default:
	}
}

// ends is the byte where the item around the offset ends.
func (w *walker) ends(offset int) int {
	if one := w.file.Enclosing(offset); one != nil {
		return one.Whole.End
	}

	return len(w.text)
}

func (w *walker) generics(pos int) {
	open := pos + 1
	if w.is(pos) != kwImpl {
		open++
	}

	w.typeParams(open, w.ends(w.start(pos)))
}

// typeParams binds the names in the angle brackets at pos and gives the place behind them.
func (w *walker) typeParams(pos, until int) int {
	if w.is(pos) != "<" {
		return pos
	}

	depth, fresh := 0, false

	for ; pos < len(w.all); pos++ {
		switch w.is(pos) {
		case "<":
			depth++
			fresh = depth == 1
		case ">":
			depth--
			if depth == 0 {
				return pos + 1
			}
		case ",":
			fresh = depth == 1
		case kwConst:
		default:
			if fresh {
				w.typeParam(pos, until)
			}

			fresh = false
		}
	}

	return pos
}

func (w *walker) typeParam(pos, until int) {
	if !w.isWord(pos) {
		return
	}

	w.bind(&binding{
		name: w.is(pos), steps: nil, at: Span{Start: w.start(pos), End: w.stop(pos)},
		from: w.start(pos), to: until, first: pos + len("T:"),
		last: w.findTyped(pos+1, len(w.all), ",", ">"), kind: Param, mode: generic,
	})
}

func (w *walker) signature(pos int) {
	name := pos + 1
	if !w.isWord(name) {
		return
	}

	until := w.ends(w.start(name))
	open := w.typeParams(name+1, until)

	if w.is(open) != "(" {
		return
	}

	closed := min(w.pair[open], len(w.all))

	for at := open + 1; at < closed; {
		next := w.findTyped(at, closed, ",")
		w.parameter(at, next, until)
		at = max(next, at) + 1
	}
}

func (w *walker) parameter(pos, end, until int) {
	colon := w.find(pos, end, ":")
	if colon == end {
		for ; pos < end; pos++ {
			if w.is(pos) == kwSelf {
				w.bind(&binding{
					name:  kwSelf,
					steps: nil,
					at:    Span{Start: w.start(pos), End: w.stop(pos)},
					from: w.start(
						pos,
					),
					to:    until,
					first: pos,
					last:  pos,
					kind:  Param,
					mode:  ownSelf,
				})
			}
		}

		return
	}

	w.pattern(pos, colon, &origin{
		from: w.stop(end - 1), to: until, first: colon + 1, last: end, kind: Param, mode: annotated,
	}, nil)
}

// origin is what the names of one pattern share.
type origin struct {
	from, to, first, last int
	kind                  Kind
	mode                  mode
}

// pattern binds the names of the pattern from pos up to end.
func (w *walker) pattern(pos, end int, source *origin, steps []step) {
	for pos < end && slices.Contains([]string{"&", kwMut, kwRef, "|", "box"}, w.is(pos)) {
		pos++
	}

	if pos >= end || len(steps) > maxHead {
		return
	}

	if bar := w.find(pos, end, "|"); bar < end {
		w.pattern(pos, bar, source, steps)

		return
	}

	switch w.is(pos) {
	case "(":
		w.sequence(pos, source, steps, step{path: nil, name: "", kind: inTuple, index: 0})
	case "[":
		w.sequence(pos, source, steps, step{path: nil, name: "", kind: inSlice, index: 0})
	default:
		w.written(pos, end, source, steps)
	}
}

// written binds the names of a pattern that begins with a name or a path.
func (w *walker) written(pos, end int, source *origin, steps []step) {
	var path []string

	for w.isWord(pos) && w.is(pos+1) == "::" {
		path = append(path, w.is(pos))
		pos += 2
	}

	if !w.isWord(pos) {
		return
	}

	switch w.is(pos + 1) {
	case "(":
		w.sequence(pos+1, source, steps,
			step{path: append(path, w.is(pos)), name: "", kind: inVariant, index: 0})
	case "{":
		w.fields(pos+1, source, steps, append(path, w.is(pos)))
	default:
		if len(path) == 0 {
			w.leaf(pos, end, source, steps)
		}
	}
}

func (w *walker) leaf(pos, end int, source *origin, steps []step) {
	name := strings.TrimPrefix(w.is(pos), "r#")
	first, _ := utf8.DecodeRuneInString(name)

	if name == "_" || keyword(name) && name != kwSelf || unicode.IsUpper(first) {
		return
	}

	w.bind(&binding{
		name: name, steps: steps, at: Span{Start: w.start(pos), End: w.stop(pos)},
		from: source.from, to: source.to, first: source.first, last: source.last,
		kind: source.kind, mode: source.mode,
	})

	if w.is(pos+1) == "@" {
		w.pattern(pos+len("x@"), end, source, steps)
	}
}

func (w *walker) sequence(open int, source *origin, steps []step, next step) {
	closed := min(w.pair[open], len(w.all))

	for pos := open + 1; pos < closed; next.index++ {
		comma := w.find(pos, closed, ",")
		w.pattern(pos, comma, source, append(slices.Clip(steps), next))
		pos = max(comma, pos) + 1
	}
}

func (w *walker) fields(open int, source *origin, steps []step, path []string) {
	closed := min(w.pair[open], len(w.all))

	for pos := open + 1; pos < closed; {
		comma := w.find(pos, closed, ",")
		colon := w.find(pos, comma, ":")
		from := pos

		if colon < comma {
			from = colon + 1
		}

		for from < comma && (w.is(from) == kwRef || w.is(from) == kwMut) {
			from++
		}

		if w.isWord(from) || colon < comma {
			next := step{path: path, name: w.is(min(from, pos)), kind: inField, index: 0}
			if colon < comma {
				next.name = w.is(pos)
			} else {
				next.name = w.is(from)
			}

			w.pattern(from, comma, source, append(slices.Clip(steps), next))
		}

		pos = max(comma, pos) + 1
	}
}

// block is the end of the block that holds pos, as a place.
func (w *walker) block(pos int) int {
	for at := pos - 1; at >= 0; at-- {
		switch w.is(at) {
		case ")", "]", "}":
			at = min(w.pair[at], at)
		case "{", "(", "[":
			return min(w.pair[at], len(w.all))
		default:
		}
	}

	return len(w.all)
}

func (w *walker) let(pos int) {
	end := w.block(pos)
	equals := w.findTyped(pos+1, end, "=", ";")
	colon := w.find(pos+1, equals, ":")
	conditional := slices.Contains([]string{"if", "while", "&"}, w.is(pos-1))

	source := &origin{
		from:  0,
		to:    w.stop(end),
		first: colon + 1,
		last:  equals,
		kind:  Local,
		mode:  annotated,
	}
	if colon == equals {
		source.mode, source.first, source.last = untyped, equals+1, equals+1
	}

	if conditional {
		body := w.find(equals+1, end, "{", "&")
		if source.mode == untyped {
			source.mode, source.last = assigned, body
		}

		block := w.find(equals+1, end, "{")
		source.from, source.to = w.start(body), w.stop(min(w.pair[min(block, len(w.all)-1)], end))
	} else {
		stop := w.find(equals, end, ";")
		if source.mode == untyped && w.is(equals) == "=" {
			source.mode, source.last = assigned, stop
		}

		source.from = w.stop(stop)
	}

	w.pattern(pos+1, min(colon, equals), source, nil)
}

func (w *walker) loop(pos int) {
	before := w.is(pos - 1)
	if pos > 0 && !slices.Contains([]string{"{", "}", ";", ":", "=", ","}, before) {
		return
	}

	within := w.find(pos+1, len(w.all), "in", "{")
	if w.is(within) != "in" {
		return
	}

	body := w.find(within+1, len(w.all), "{")
	if w.is(body) != "{" {
		return
	}

	w.pattern(pos+1, within, &origin{
		from: w.start(body), to: w.stop(w.pair[body]), first: within + 1, last: body,
		kind: Local, mode: iterated,
	}, nil)
}

func (w *walker) match(pos int) {
	open := w.find(pos+1, len(w.all), "{")
	if w.is(open) != "{" {
		return
	}

	closed := min(w.pair[open], len(w.all))

	for arm := open + 1; arm < closed; {
		arrow := w.find(arm, closed, "=>")
		if arrow >= closed {
			return
		}

		var stop int

		if w.is(arrow+1) == "{" {
			stop = w.after(arrow + 1)
		} else {
			stop = w.find(arrow+1, closed, ",")
		}

		guard := w.find(arm, arrow, "if")
		w.pattern(arm, guard, &origin{
			from: w.start(arm), to: w.start(stop), first: pos + 1, last: open,
			kind: Local, mode: assigned,
		}, nil)

		arm = stop
		if w.is(arm) == "," {
			arm++
		}
	}
}

func (w *walker) closure(pos int) {
	before := w.is(pos - 1)
	if !slices.Contains([]string{"(", ",", "=", "{", ";", "=>", kwMove, "return", "["}, before) {
		return
	}

	closed := w.findTyped(pos+1, len(w.all), "|", ";", "{")
	if w.is(closed) != "|" || closed == pos+1 {
		return
	}

	var stop int

	if w.is(closed+1) == "{" {
		stop = w.after(closed + 1)
	} else {
		stop = w.find(closed+1, len(w.all), ",", ";")
	}

	for param := pos + 1; param < closed; {
		next := w.findTyped(param, closed, ",")
		colon := w.find(param, next, ":")
		source := &origin{
			from: w.stop(closed), to: w.start(stop), first: colon + 1, last: next,
			kind: Param, mode: annotated,
		}

		if colon == next {
			source.mode = untyped
		}

		w.pattern(param, colon, source, nil)
		param = max(next, param) + 1
	}
}

// lambda binds "λ a b." to the end of the group around it.
func (w *walker) lambda(pos int) {
	dot := pos + 1
	for w.isWord(dot) {
		dot++
	}

	if w.is(dot) != "." {
		return
	}

	w.dots[dot] = true
	until := w.stop(min(w.block(pos), len(w.all)-1))

	lifted := w.is(pos-2) == "Lifted" //nolint:mnd // behind "("

	for bound := pos + 1; bound < dot; bound++ {
		source := &origin{
			from: w.stop(dot), to: until, first: bound, last: bound, kind: Local, mode: untyped,
		}
		// Rattle's Lifted relation of next_gives takes the iterator before and after.
		if lifted && (bound == pos+1 || bound == dot-1) {
			source.mode = ownState
		}

		w.leaf(bound, dot, source, nil)
	}
}

// forAll binds the names of "(a b : T) →".
func (w *walker) forAll(pos int) {
	if w.is(pos-1) != ")" {
		return
	}

	closed := pos - 1
	open := min(w.pair[closed], closed)
	colon := w.find(open+1, closed, ":")

	if colon == closed {
		return
	}

	until := w.stop(min(w.block(pos), len(w.all)-1))
	for at := open + 1; at < colon; at++ {
		w.leaf(at, colon, &origin{
			from: w.stop(pos), to: until, first: colon + 1, last: closed, kind: Local,
			mode: annotated,
		}, nil)
	}
}

// arm binds the names of "Ok d ↦" in an elim, typed by what the elim takes apart.
func (w *walker) arm(pos int) {
	first := pos - 1
	for w.isWord(first-1) || w.is(first-1) == "." {
		first--
	}

	open := w.openOf(first)
	closed := min(w.block(first), len(w.all)-1)
	elim := open - 1

	for elim > 0 && w.is(elim) != "elim" && w.is(elim) != "{" {
		elim--
	}

	until := w.stop(w.find(pos+1, closed, "|"))
	if w.find(pos+1, closed, "|") >= closed {
		until = w.stop(closed)
	}

	constructor := first
	for w.is(constructor+1) == "." {
		constructor += len(".x")
	}

	variant := []string{w.is(constructor)}
	for at := constructor + 1; at < pos; at++ {
		inside := step{path: variant, name: "", kind: inVariant, index: at - constructor - 1}
		w.leaf(at, pos, &origin{
			from: w.stop(pos), to: until, first: elim + 1, last: open, kind: Local, mode: assigned,
		}, []step{inside})
	}
}

// openOf is the bracket that holds pos, as a place.
func (f *facts) openOf(pos int) int {
	for at := pos - 1; at >= 0; at-- {
		switch f.is(at) {
		case ")", "]", "}":
			at = min(f.pair[at], at)
		case "{", "(", "[":
			return at
		default:
		}
	}

	return 0
}

// names lists every word that names something.
func (w *walker) names() {
	known := w.marks()
	words := 0

	for pos := range w.all {
		if w.isWord(pos) && !w.skip[pos] {
			words++
		}
	}

	w.sites, w.spare = slices.Grow(w.sites, words), make([]string, 0, words)

	for pos := range w.all {
		if w.isWord(pos) && !w.skip[pos] {
			w.name(pos, &known)
		}
	}
}

// marks holds what the file already says about its words, by where they are.
type marks struct {
	bound    map[int]int
	uses     map[int]string
	literals map[int][]string
}

func (w *walker) marks() marks {
	out := marks{
		bound:    make(map[int]int, len(w.binds)),
		uses:     make(map[int]string, len(w.file.Uses)),
		literals: w.literals(),
	}
	for index := range w.binds {
		out.bound[w.binds[index].at.Start] = index
	}

	for _, use := range w.file.Uses {
		out.uses[use.At.Start] = use.Path
	}

	return out
}

func (w *walker) name(pos int, known *marks) {
	text := strings.TrimPrefix(w.is(pos), "r#")
	w.spare = append(w.spare, text)
	one := site{
		parts: w.spare[len(w.spare)-1 : len(w.spare) : len(w.spare)], owner: nil,
		at: Span{Start: w.start(pos), End: w.stop(pos)}, tok: pos, bind: -1, role: plain,
		called: w.calledAt(pos),
	}

	item, isItem := w.items[one.at.Start]
	index, isBinding := known.bound[one.at.Start]

	switch {
	case isItem && w.file.Items[item].Kind != Impl:
		one.role = declares
	case isBinding:
		one.bind = index
	case keyword(text) && !slices.Contains([]string{kwSelf, kwCrate, kwSuper}, text):
		return
	case w.member(&one, pos):
	case w.record(&one, pos):
	default:
		w.path(&one, pos, known.literals)
	}

	if path, used := known.uses[one.at.Start]; used {
		one.parts, one.role, one.bind = strings.Split(path, "::"), plain, -1
	}

	w.sites = append(w.sites, one)
}

func (w *walker) calledAt(pos int) bool {
	if w.is(pos+1) == "::" && w.is(pos+2) == "<" { //nolint:mnd // a turbofish
		pos = w.findTyped(pos+3, len(w.all), ">") //nolint:mnd // behind the angle bracket
	}

	return w.is(pos+1) == "("
}

// member marks a word behind a dot.
func (w *walker) member(one *site, pos int) bool {
	if w.is(pos-1) != "." || w.dots[pos-1] || w.is(pos-2) == "." { //nolint:mnd // a range
		return false
	}

	one.role = member
	//nolint:mnd // the word before the dot
	head := w.is(pos - 2)
	if (head == specsModule || w.aliases[head] && w.is(pos-3) != ".") && //nolint:mnd // one dot back
		w.local(head, one.at.Start) < 0 {
		one.role = specName
	}

	return true
}

// specsAliases are the names that "use a.specs.B as name" gives modules of the specs.
func (w *walker) specsAliases() map[string]bool {
	out := map[string]bool{}

	for pos := range w.all {
		if w.is(pos) != "as" {
			continue
		}

		for at := pos - 1; at > 0 && (w.isWord(at) || w.is(at) == "." || w.is(at) == "::"); at-- {
			if w.is(at) == specsModule {
				out[w.is(pos+1)] = true
			}
		}
	}

	return out
}

// record marks a label of "record { name = value; }". Behind a lambda the record defines a
// model, whose names are its own.
func (w *walker) record(one *site, pos int) bool {
	if w.is(pos+1) != "=" || w.is(pos-1) != "{" && w.is(pos-1) != ";" {
		return false
	}

	open := w.openOf(pos)
	if w.is(open-1) != recordWord || w.dots[open-2] {
		return false
	}

	one.role = recordLabel

	return true
}

// path marks a word as a field label or a path.
func (w *walker) path(one *site, pos int, literals map[int][]string) {
	owner := literals[w.open[pos]]
	inLiteral := owner != nil && (w.is(pos-1) == "{" || w.is(pos-1) == ",")

	if inLiteral && w.is(pos+1) == ":" {
		one.role, one.owner = label, owner

		return
	}

	w.qualify(one, pos)

	if len(one.parts) != 1 {
		return
	}

	w.bindPath(one, pos)

	// A shorthand names the local and the field.
	if inLiteral && (w.is(pos+1) == "," || w.is(pos+1) == "}") {
		one.owner = owner
	}
}

// qualify adds the segments written before the word.
func (w *walker) qualify(one *site, pos int) {
	step := len("::")
	for start := pos - step; w.is(start+1) == "::" && w.isWord(start); start -= step {
		one.parts = slices.Insert(one.parts, 0, w.is(start))
	}
}

// bindPath gives a plain word its local. Before "::" only a type parameter counts.
func (w *walker) bindPath(one *site, pos int) {
	index := w.local(one.parts[0], one.at.Start)
	if index >= 0 && (w.is(pos+1) != "::" || w.binds[index].mode == generic) {
		one.bind = index
	}
}

// openings gives each place the brace that it stands in directly, or -1.
func (w *words) openings() []int {
	out := make([]int, len(w.all))
	now := -1

	var before []int

	for pos := range w.all {
		out[pos] = now

		switch w.is(pos) {
		case "{":
			before, now = append(before, now), pos
		case "(", "[":
			before, now = append(before, now), -1
		case ")", "]", "}":
			if len(before) > 0 {
				now, before = before[len(before)-1], before[:len(before)-1]
			}
		case ";":
			now = -1
		default:
		}
	}

	return out
}

// literals gives, for the brace of each struct literal or pattern, the path of the struct.
func (w *walker) literals() map[int][]string {
	out := map[int][]string{}

	for pos := range w.all {
		if w.is(pos) != "{" || !w.isWord(pos-1) {
			continue
		}

		name := w.is(pos - 1)
		first, _ := utf8.DecodeRuneInString(name)

		if !unicode.IsUpper(first) || strings.ToUpper(name) == name && len(name) > 1 {
			continue
		}

		path, start := []string{name}, pos-1
		for w.is(start-1) == "::" && w.isWord(start-2) { //nolint:mnd // the word before the sign
			start -= 2
			path = slices.Insert(path, 0, w.is(start))
		}

		if slices.Contains(
			[]string{
				kwStruct,
				kwEnum,
				kwUnion,
				kwTrait,
				kwImpl,
				kwMod,
				kwFor,
				"->",
				kwDyn,
				"+",
				":",
			},
			w.is(start-1),
		) {
			continue
		}

		out[pos] = path
	}

	return out
}

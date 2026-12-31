package ide

import (
	"crypto/sha256"
	"path"
	"slices"
	"strings"
)

// The limits keep the work on a hostile file in proportion to its size.
const (
	maxDepth = 64
	maxHead  = 8
)

// parser walks the lexemes of a file that are not comments. end holds, for every opening
// bracket, the place of its closing one.
type parser struct {
	out *File
	all []lexeme
	at  []int
	end []int
}

// scope is what an item stands in.
type scope struct {
	container, path       string
	depth                 int
	test, ghost, implicit bool
}

// head is what stands before the keyword of an item.
type head struct {
	vis                 string
	start               int
	public, test, ghost bool
}

// Read never fails, and broken parts are in Broken.
func Read(name, text string) *File {
	out := &File{
		Path: name, Text: text, Lang: Rattle,
		Items: nil, Uses: nil, Holes: nil, Broken: nil,
	}
	if path.Ext(name) == ".antt" {
		return readAnTT(out)
	}

	unit := &parser{out: out, all: lex(text), at: nil, end: nil}
	unit.at = make([]int, 0, len(unit.all))

	for index, one := range unit.all {
		if one.open {
			out.Broken = append(out.Broken, Span{Start: one.start, End: one.end})
		}

		if one.class != comment {
			unit.at = append(unit.at, index)
		}
	}

	unit.brackets()
	unit.holes()
	unit.items(0, len(unit.at), &scope{
		container: "", path: "", depth: 0, test: false, ghost: false, implicit: false,
	})

	return out
}

func (p *parser) lexeme(pos int) lexeme { return p.all[p.at[pos]] }

// is gives the text of the word or sign at pos, and nothing for a literal or past the end.
func (p *parser) is(pos int) string {
	if pos < 0 || pos >= len(p.at) || p.lexeme(pos).class == literal {
		return ""
	}

	return p.out.Text[p.lexeme(pos).start:p.lexeme(pos).end]
}

func (p *parser) isWord(pos int) bool {
	return pos >= 0 && pos < len(p.at) && p.lexeme(pos).class == word
}

func (p *parser) start(pos int) int {
	if pos >= len(p.at) {
		return len(p.out.Text)
	}

	return p.lexeme(pos).start
}

// stop is the byte after the lexeme before pos.
func (p *parser) stop(pos int) int {
	pos = min(pos, len(p.at))
	if pos <= 0 {
		return 0
	}

	return p.lexeme(pos - 1).end
}

func (p *parser) broken(pos int) {
	p.out.Broken = append(p.out.Broken, Span{Start: p.start(pos), End: p.stop(pos + 1)})
}

func (p *parser) brackets() {
	pairs := map[string]string{")": "(", "]": "[", "}": "{"}
	p.end = make([]int, len(p.at))
	open := map[string][]int{}

	var order []int

	for pos := range p.at {
		p.end[pos] = pos
		text := p.is(pos)

		switch text {
		case "(", "[", "{":
			p.end[pos] = len(p.at)
			open[text] = append(open[text], pos)
			order = append(order, pos)
		case ")", "]", "}":
			same := open[pairs[text]]
			if len(same) == 0 {
				p.broken(pos)

				continue
			}

			match := same[len(same)-1]
			for order[len(order)-1] != match {
				left := order[len(order)-1]
				order = order[:len(order)-1]
				open[p.is(left)] = open[p.is(left)][:len(open[p.is(left)])-1]
				p.end[left] = pos - 1
				p.broken(left)
			}

			order = order[:len(order)-1]
			open[pairs[text]] = same[:len(same)-1]
			p.end[match] = pos
		default:
		}
	}

	for _, left := range order {
		p.broken(left)
	}
}

// after is the place behind the bracket group at pos, or the next place.
func (p *parser) after(pos int) int {
	if pos >= len(p.end) {
		return len(p.at)
	}

	return max(p.end[pos], pos) + 1
}

func (p *parser) holes() {
	for pos := range p.at {
		name := p.is(pos)
		if (name == "todo" || name == "unimplemented") && p.is(pos+1) == "!" {
			last := p.after(pos + 2) //nolint:mnd // behind the name and the bang
			p.out.Holes = append(p.out.Holes, Span{Start: p.start(pos), End: p.stop(last)})
		}
	}
}

func (p *parser) items(pos, end int, outer *scope) {
	for pos < end {
		pos = max(p.item(pos, end, outer), pos+1)
	}
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (p *parser) head(pos int, outer *scope) (head, int) {
	out := head{start: pos, public: false, test: outer.test, ghost: outer.ghost, vis: ""}
	pos = p.attributes(pos, &out)

	if p.is(pos) == kwPub {
		out.public, out.vis = true, kwPub
		pos++

		if p.is(pos) == "(" {
			out.vis = p.is(pos + 1)
			pos = p.after(pos)
		}
	}

	for range maxHead {
		if !p.modifier(pos) {
			break
		}

		out.ghost = out.ghost || p.is(pos) == kwGhost
		pos++

		// The name of an outside interface, such as "C".
		if pos < len(p.at) && p.lexeme(pos).class == literal {
			pos++
		}
	}

	return out, pos
}

func (p *parser) attributes(pos int, note *head) int {
	for p.is(pos) == "#" {
		open := pos + 1
		if p.is(open) == "!" {
			open++
			note.start = p.after(open)
		}

		if p.is(open) != "[" {
			return open
		}

		note.test = note.test || p.saysTest(open+1, p.end[open])
		pos = p.after(open)
	}

	return pos
}

func (p *parser) saysTest(pos, end int) bool {
	words := map[string]bool{}
	for spot := pos; spot < min(end, len(p.at)); spot++ {
		words[p.is(spot)] = true
	}

	return p.is(pos) == "test" ||
		p.is(pos) == "cfg" && words["test"] && !words["not"] && !words["any"]
}

func (p *parser) modifier(pos int) bool {
	switch p.is(pos) {
	case kwUnsafe, kwAsync, "default", kwGhost:
		return p.isWord(pos+1) || p.is(pos+1) == "{"
	case kwExtern:
		return p.is(pos+1) != kwCrate
	case kwConst:
		return slices.Contains([]string{"fn", kwUnsafe, kwAsync, kwExtern}, p.is(pos+1))
	default:
		return false
	}
}

// item reads the item at pos and gives the place behind it.
func (p *parser) item(pos, end int, outer *scope) int {
	note, pos := p.head(pos, outer)

	switch p.is(pos) {
	case "fn":
		return p.function(&note, pos, end, outer)
	case "struct", "union", kwEnum:
		return p.shape(&note, pos, end, outer)
	case "trait", kwMod:
		return p.holder(&note, pos, end, outer)
	case "impl":
		return p.impl(&note, pos, end, outer)
	case kwConst, "static", kwType:
		return p.value(&note, pos, end, outer)
	case "macro_rules":
		return p.macro(&note, pos, outer)
	case kwUse:
		return p.use(pos+1, p.until(pos, end, ";"), false, note.vis)
	case "{", "(", "[":
		return p.after(pos)
	default:
		return pos + 1
	}
}

// until is the place of the first of the signs outside brackets, or end.
func (p *parser) until(pos, end int, signs ...string) int {
	for pos < end {
		text := p.is(pos)
		if slices.Contains(signs, text) {
			return pos
		}

		if text == "(" || text == "[" || text == "{" {
			pos = p.after(pos)

			continue
		}

		pos++
	}

	return end
}

// add puts the item whose name stands at name into the file, and gives its place.
func (p *parser) add(kind Kind, note *head, name int, outer *scope) int {
	if !p.isWord(name) {
		p.broken(name)

		return -1
	}

	text := strings.TrimPrefix(p.is(name), "r#")
	full := text

	if outer.path != "" {
		full = outer.path + "::" + text
	}

	p.out.Items = append(p.out.Items, Item{
		Kind: kind, Name: text, Path: full, Container: outer.container,
		Public: note.public || outer.implicit, Ghost: note.ghost, Test: note.test,
		At:   Span{Start: p.start(name), End: p.stop(name + 1)},
		Body: Span{Start: 0, End: 0}, Whole: Span{Start: p.start(note.start), End: 0},
		Signature: "", Doc: p.doc(note.start), Clauses: nil, Hash: [32]byte{},
	})

	return len(p.out.Items) - 1
}

// finish closes the item behind last, with its signature up to sign.
func (p *parser) finish(made int, note *head, sign, last int) {
	if made < 0 {
		return
	}

	item := &p.out.Items[made]
	item.Whole.End = max(p.stop(last), item.At.End)
	from := p.start(p.signatureStart(note.start))
	item.Signature = strings.TrimSpace(p.out.Text[from:max(p.stop(sign), from)])
	item.Hash = p.hash(item.Whole)
}

func (p *parser) signatureStart(pos int) int {
	for p.is(pos) == "#" && p.is(pos+1) == "[" {
		pos = p.after(pos + 1)
	}

	return pos
}

func (p *parser) hash(whole Span) [32]byte {
	sum := sha256.New()
	from := whole.Start

	first, _ := slices.BinarySearchFunc(p.all, whole.Start, func(one lexeme, at int) int {
		return one.start - at
	})
	for _, one := range p.all[first:] {
		if one.start >= whole.End {
			break
		}

		if one.class == comment {
			_, _ = sum.Write([]byte(p.out.Text[from:one.start]))
			from = one.end
		}
	}

	if from < whole.End {
		_, _ = sum.Write([]byte(p.out.Text[from:whole.End]))
	}

	return [32]byte(sum.Sum(nil))
}

// doc is the text of the documentation comments right before pos.
func (p *parser) doc(pos int) string {
	if pos >= len(p.at) {
		return ""
	}

	var lines []string

	for index := p.at[pos] - 1; index >= 0 && p.all[index].class == comment; index-- {
		text := p.out.Text[p.all[index].start:p.all[index].end]

		switch {
		case strings.HasPrefix(text, "///") && !strings.HasPrefix(text, "////"):
			lines = append(lines, strings.TrimPrefix(strings.TrimRight(text[3:], "\r"), " "))
		case strings.HasPrefix(text, "/**") && len(text) > len("/**/"):
			lines = append(lines, strings.TrimSpace(strings.TrimSuffix(text[3:], "*/")))
		default:
		}
	}

	slices.Reverse(lines)

	return strings.Join(lines, "\n")
}

func (p *parser) function(note *head, pos, end int, outer *scope) int {
	made := p.add(Func, note, pos+1, outer)
	spot, sign, clauses := p.signature(pos+2, end) //nolint:mnd // behind fn and the name
	last := min(p.after(spot), end)

	if made >= 0 {
		p.out.Items[made].Clauses = clauses
		if p.is(spot) == "{" {
			p.out.Items[made].Body = Span{Start: p.start(spot), End: p.stop(last)}
		}
	}

	p.finish(made, note, sign, last)

	return last
}

// signature gives the place of the body or the semicolon, the place where the signature ends and
// the contract clauses.
//
//nolint:gocritic,revive // nonamedreturns forbids the names they ask for
func (p *parser) signature(spot, end int) (int, int, []Clause) {
	sign := -1

	var clauses []Clause

	for spot < end {
		text := p.is(spot)
		brace := p.clauseAt(spot)

		switch {
		case brace > 0:
			if sign < 0 {
				sign = spot
			}

			clauses = p.contract(clauses, spot, brace)
			spot = p.after(brace)
		case text == "(" || text == "[":
			spot = p.after(spot)
		case text == "{" || text == ";":
			end = spot
		default:
			spot++
		}
	}

	if sign < 0 {
		sign = spot
	}

	return spot, sign, clauses
}

// contract reads the clause at pos. A ghost block is none, but may import.
func (p *parser) contract(clauses []Clause, pos, brace int) []Clause {
	if p.is(pos) != kwGhost {
		clauses = append(clauses, p.clause(pos, brace))
	}

	p.contractUses(brace)

	return clauses
}

const labelled = 3

// clauseAt gives the place of the brace that opens a contract clause at pos, or 0.
func (p *parser) clauseAt(pos int) int {
	switch p.is(pos) {
	case "requires", "ensures", "total_if", "panics_only_if", "always", "canceled", "spec", kwGhost:
	default:
		return 0
	}

	from := pos + 1
	if p.is(from) == "*" {
		from++
	}

	for at := from; at < min(len(p.at), from+labelled); at++ {
		if p.is(at) == "{" {
			return at
		}

		if !p.isWord(at) && p.is(at) != ":" {
			return 0
		}
	}

	return 0
}

func (p *parser) clause(pos, brace int) Clause {
	kind, from := p.is(pos), pos+1
	if p.is(from) == "*" {
		kind, from = kind+"*", from+1
	}

	name := ""
	if from < brace && p.isWord(from) {
		name = p.is(from)
	}

	closed := p.end[brace]
	stop := p.start(closed)

	return Clause{
		Kind: kind, Name: name,
		Text: strings.TrimSpace(p.out.Text[p.stop(brace+1):max(stop, p.stop(brace+1))]),
		At:   Span{Start: p.start(pos), End: p.stop(p.after(brace))},
	}
}

func (p *parser) contractUses(brace int) {
	for spot := brace + 1; spot < min(p.end[brace], len(p.at)); spot++ {
		if p.is(spot) == kwUse {
			spot = p.use(spot+1, p.until(spot, p.end[brace], ";"), true, "") - 1
		}
	}
}

// shape reads a struct, a union or an enum with its fields or variants.
func (p *parser) shape(note *head, pos, end int, outer *scope) int {
	kind, member := Struct, Field
	if p.is(pos) == kwEnum {
		kind, member = Enum, Variant
	}

	made := p.add(kind, note, pos+1, outer)
	open := p.until(pos+2, end, "{", ";") //nolint:mnd // behind the keyword and the name
	last := min(p.after(open), end)

	if p.is(open) == "{" && made >= 0 {
		p.out.Items[made].Body = Span{Start: p.start(open), End: p.stop(last)}
		p.members(member, open, p.inside(outer, p.out.Items[made].Name, note), note.public)
	}

	p.finish(made, note, open, last)

	return last
}

func (*parser) inside(outer *scope, name string, note *head) *scope {
	full := name
	if outer.path != "" {
		full = outer.path + "::" + name
	}

	return &scope{
		container: name, path: full, depth: outer.depth + 1, test: note.test, ghost: note.ghost,
		implicit: false,
	}
}

func (p *parser) members(kind Kind, open int, outer *scope, public bool) {
	closed := min(p.end[open], len(p.at))

	for pos := open + 1; pos < closed; {
		note, name := p.head(pos, outer)
		if kind == Variant {
			note.public = public
		}

		next := p.comma(name, closed)

		if p.isWord(name) {
			made := p.add(kind, &note, name, outer)
			p.finish(made, &note, next, next)
		}

		pos = max(next, pos) + 1
	}
}

// comma is the place of the comma that ends a member, which angle brackets may hold too.
func (p *parser) comma(pos, end int) int {
	angles := 0

	for pos < end {
		switch p.is(pos) {
		case "<":
			angles++
		case ">":
			angles--
		case ",":
			if angles <= 0 {
				return pos
			}
		case "(", "[", "{":
			pos = p.after(pos)

			continue
		default:
		}

		pos++
	}

	return end
}

// holder reads a trait or a module with its items.
func (p *parser) holder(note *head, pos, end int, outer *scope) int {
	kind := Trait
	if p.is(pos) == kwMod {
		kind = Module
	}

	made := p.add(kind, note, pos+1, outer)
	open := p.until(pos+2, end, "{", ";") //nolint:mnd // behind the keyword and the name
	last := min(p.after(open), end)

	if p.is(open) == "{" && made >= 0 {
		p.out.Items[made].Body = Span{Start: p.start(open), End: p.stop(last)}
		below := p.inside(outer, p.out.Items[made].Name, note)
		below.implicit = kind == Trait && note.public

		if below.depth < maxDepth {
			p.items(open+1, min(p.end[open], len(p.at)), below)
		}
	}

	p.finish(made, note, open, last)

	return last
}

// angled is the place behind the angle brackets at pos.
func (p *parser) angled(pos, end int) int {
	if p.is(pos) != "<" {
		return pos
	}

	depth := 0

	for ; pos < end; pos++ {
		switch p.is(pos) {
		case "<":
			depth++
		case ">":
			depth--
			if depth == 0 {
				return pos + 1
			}
		default:
		}
	}

	return end
}

func (p *parser) impl(note *head, pos, end int, outer *scope) int {
	open := p.until(pos+1, end, "{", ";")
	name := p.implemented(pos+1, open)
	last := min(p.after(open), end)

	made := p.add(Impl, note, max(name, pos), outer)
	if made >= 0 && p.is(open) == "{" {
		p.out.Items[made].Body = Span{Start: p.start(open), End: p.stop(last)}
		below := p.inside(outer, p.out.Items[made].Name, note)

		if below.depth < maxDepth {
			p.items(open+1, min(p.end[open], len(p.at)), below)
		}
	}

	p.finish(made, note, open, last)

	return last
}

// implemented is the place of the name of the type that an impl is for.
func (p *parser) implemented(pos, open int) int {
	name := -1

	for spot := p.angled(pos, open); spot < open && p.is(spot) != "where"; {
		switch {
		case p.is(spot) == "for":
			name = -1
		case p.is(spot) == "<":
			spot = p.angled(spot, open)

			continue
		case p.isWord(spot) && p.is(spot) != "dyn" && p.is(spot) != kwMut:
			name = spot
		default:
		}

		spot++
	}

	return name
}

// value reads a constant, a static or a type alias.
func (p *parser) value(note *head, pos, end int, outer *scope) int {
	kind := Const
	if p.is(pos) == kwType {
		kind = Alias
	}

	name := pos + 1
	if p.is(name) == kwMut {
		name++
	}

	made := p.add(kind, note, name, outer)
	stop := p.until(name+1, end, ";")
	last := min(stop+1, end)
	p.finish(made, note, stop, last)

	return last
}

func (p *parser) macro(note *head, pos int, outer *scope) int {
	name := pos + 2 //nolint:mnd // behind macro_rules and the bang
	made := p.add(Macro, note, name, outer)
	last := p.after(name + 1)
	p.finish(made, note, name+1, last)

	return last
}

// uses is what one use declaration adds.
type uses struct {
	*parser

	vis      string
	end      int
	contract bool
}

// use reads a use declaration from pos up to end, and gives the place behind it.
func (p *parser) use(pos, end int, contract bool, vis string) int {
	(&uses{parser: p, end: end, contract: contract, vis: vis}).tree(pos, end, "", 0)

	return end + 1
}

func (u *uses) add(name, full string, at int) {
	u.out.Uses = append(u.out.Uses, Use{
		Name: name, Path: full, At: Span{Start: u.start(at), End: u.stop(at + 1)},
		InContract: u.contract, Vis: u.vis,
	})
}

func (u *uses) tree(pos, end int, prefix string, depth int) {
	for ; pos < end; pos++ {
		switch {
		case u.is(pos) == "{" && depth < maxDepth:
			u.group(pos, prefix, depth)

			return
		case u.is(pos) == "*":
			u.add("*", join(prefix, "*"), pos)

			return
		case u.isWord(pos) && u.is(pos+1) == "::" && pos+1 < end:
			prefix = join(prefix, strings.TrimPrefix(u.is(pos), "r#"))
			pos++
		case u.isWord(pos):
			u.leaf(pos, end, prefix)

			return
		default:
		}
	}
}

func (u *uses) group(pos int, prefix string, depth int) {
	closed := min(u.end, u.parser.end[pos])
	for spot := pos + 1; spot < closed; {
		next := u.comma(spot, closed)
		u.tree(spot, next, prefix, depth+1)
		spot = next + 1
	}
}

func (u *uses) leaf(pos, end int, prefix string) {
	name := strings.TrimPrefix(u.is(pos), "r#")
	full := join(prefix, name)

	if name == kwSelf && prefix != "" {
		full = prefix
		name = full[strings.LastIndex(full, ":")+1:]
	}

	if u.is(pos+1) == "as" && pos+2 < end {
		pos += 2
		name = u.is(pos)
	}

	u.add(name, full, pos)
}

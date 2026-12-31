package calls

import (
	"io/fs"
	"path"
	"slices"
	"strings"
)

type reference struct {
	path   []string
	public bool
}

type module struct {
	crate  *crate
	parent *module
	mods   map[string]*module
	types  map[string]*typ
	funcs  map[string]*function
	uses   map[string][]reference
	hidden map[string]bool
	path   string
	globs  []reference
	depth  int
	// block marks the inside of a function, which also sees the names around it.
	block bool
}

// The limits keep the work on a hostile file in proportion to its size.
const (
	maxDepth = 64
	maxPath  = 32
	maxUses  = 16
	maxGlobs = 64
	maxHead  = 8
)

// loose is code outside any function body, whose uses of packages are not resolved for certain.
type loose struct {
	scope  *module
	source *source
	at     span
}

type typ struct {
	module  *module
	methods map[string][]*function
	name    string
	alias   []string
	trait   bool
}

type owner struct {
	typ     *typ
	generic map[string]bool
	path    []string
	trait   bool
}

type span struct {
	from, end int
}

type function struct {
	scope   *module
	home    *module
	owner   *owner
	source  *source
	bound   map[string]int
	generic map[string]bool
	name    string
	holes   []span
	body    span
	// start and signed are the tokens at which the signature begins and ends.
	start, signed int
	contract      bool
	// claimable marks a contract that core makes a claim from.
	claimable bool
	requires  bool
	method    bool
}

type implementation struct {
	scope *module
	owner *owner
	funcs []*function
}

type parser struct {
	*source

	crate *crate
	dir   string
}

type marks struct {
	path     string
	test     bool
	contract bool
}

func newModule(from *crate, parent *module, name string) *module {
	full := name
	if parent != nil && name != "" {
		full = parent.path + "::" + name
	} else if parent != nil {
		full = parent.path
	}

	depth := 0
	if parent != nil {
		depth = parent.depth + 1
	}

	return &module{
		depth: depth, crate: from, parent: parent, path: full, block: parent != nil && name == "",
		mods: map[string]*module{}, types: map[string]*typ{}, funcs: map[string]*function{},
		uses: map[string][]reference{}, hidden: map[string]bool{}, globs: nil,
	}
}

func (c *crate) load(into *module, file, dir string) bool {
	if c.seen[file] {
		return false
	}

	raw, err := fs.ReadFile(c.files, file)
	if err != nil {
		return false
	}

	c.seen[file] = true
	unit := parser{source: c.memo.read(file, string(raw)), crate: c, dir: dir}
	unit.modPath = into.path
	c.sources = append(c.sources, unit.source)
	unit.items(into, 0, len(unit.tokens))

	return true
}

func (p *parser) at(pos int) string {
	if pos < 0 || pos >= len(p.tokens) || p.tokens[pos].kind == literal {
		return ""
	}

	return p.tokens[pos].text
}

func (p *parser) isWord(pos int) bool {
	return pos >= 0 && pos < len(p.tokens) && p.tokens[pos].kind == word
}

func (p *parser) items(scope *module, pos, end int) {
	for pos < end {
		pos = p.item(scope, pos, end)
	}
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (p *parser) attributes(pos int) (marks, int) {
	var out marks

	for p.at(pos) == "#" {
		open := pos + 1
		if p.at(open) == "!" {
			open++
		}

		if p.at(open) != "[" {
			return out, pos + 1
		}

		end := p.ends[open]
		p.mark(&out, open+1, end)
		pos = end
	}

	return out, pos
}

func (p *parser) mark(out *marks, pos, end int) {
	name := p.at(pos)

	words := map[string]bool{}
	for spot := pos; spot < end; spot++ {
		words[p.at(spot)] = true
	}

	switch name {
	case "total", "never_panics":
		out.contract = true
	case wordTest:
		out.test = true
	case "cfg":
		out.test = out.test || words[wordTest] && !words["not"] && !words["any"]
	case "path":
		out.path = "?"
	default:
	}
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (p *parser) head(pos int) (bool, int) {
	public := p.at(pos) == wordPub
	if public {
		pos++
		if p.at(pos) == "(" {
			pos = p.ends[pos]
		}
	}

	for spot := pos; spot < pos+maxHead; spot++ {
		switch {
		case p.at(spot) == "fn", p.at(spot) == wordImpl, p.at(spot) == wordTrait:
			return public, spot
		case !slices.Contains([]string{wordConst, wordUnsafe, wordAsync, wordExtern, "default"}, p.at(spot)):
			if spot < len(p.tokens) && p.tokens[spot].kind == literal &&
				p.at(spot-1) == wordExtern {
				continue
			}

			return public, pos
		default:
		}
	}

	return public, pos
}

func (p *parser) itemEnd(pos, end int) int {
	untilSemicolon := slices.Contains([]string{wordUse, wordConst, wordStatic, wordType}, p.at(pos))

	for pos < end {
		switch p.at(pos) {
		case ";":
			return pos + 1
		case "{":
			if !untilSemicolon {
				return p.ends[pos]
			}
		default:
		}

		pos = p.ends[pos]
	}

	return end
}

func (p *parser) item(scope *module, pos, end int) int {
	note, pos := p.attributes(pos)
	public, pos := p.head(pos)

	if note.test {
		return max(p.itemEnd(pos, end), pos+1)
	}

	name := p.at(pos + 1)

	declares := []string{wordMod, "fn", "struct", "enum", "union", wordType, wordTrait}
	if !slices.Contains(declares, p.at(pos)) {
		return p.unnamed(scope, pos, end, public)
	}

	stop := p.itemEnd(pos, end)

	switch p.at(pos) {
	case wordMod:
		p.module(scope, &note, name, pos+2) //nolint:mnd // after mod and the name
	case "fn":
		made := p.function(scope, pos, stop, note.contract)
		scope.funcs[made.name] = made
	case wordTrait:
		p.trait(scope, pos, stop)
	default:
		p.leave(scope, pos, stop)
		scope.types[name] = p.typ(scope, pos, stop)
	}

	if !public {
		scope.hidden[name] = true
	}

	return max(stop, pos+1)
}

// leave notes code of the project that no function body holds.
func (p *parser) leave(scope *module, from, end int) {
	if p.crate.pkg == nil && from < end {
		code := loose{scope: scope, source: p.source, at: span{from: from, end: end}}
		p.crate.loose = append(p.crate.loose, code)
	}
}

func (p *parser) unnamed(scope *module, pos, end int, public bool) int {
	invoked := p.isWord(pos) && p.at(pos+1) == "!"
	if !invoked &&
		!slices.Contains(
			[]string{wordUse, wordImpl, wordConst, wordStatic, wordExtern, "macro_rules"},
			p.at(pos),
		) {
		return p.ends[min(pos, len(p.ends)-1)]
	}

	stop := p.itemEnd(pos, end)

	switch p.at(pos) {
	case wordUse:
		p.tree(scope, reference{path: nil, public: public}, pos+1)
	case wordImpl:
		p.impl(scope, pos, stop)
	case wordConst, wordStatic:
		p.constant(scope, pos, stop)
	case wordExtern:
		p.external(scope, pos, public)
	default:
		p.leave(scope, pos, stop)
	}

	return max(stop, pos+1)
}

func (p *parser) external(scope *module, pos int, public bool) {
	if p.at(pos+1) != "crate" {
		return
	}

	name := p.at(pos + 2) //nolint:mnd // extern crate name
	alias := name

	if p.at(pos+3) == "as" { //nolint:mnd // extern crate name as alias
		alias = p.at(pos + 4) //nolint:mnd // extern crate name as alias
	}

	scope.uses[alias] = append(
		scope.uses[alias], reference{path: []string{"::", name}, public: public},
	)
}

func (p *parser) module(scope *module, note *marks, name string, pos int) {
	if scope.depth >= maxDepth {
		return
	}

	made := newModule(p.crate, scope, name)
	scope.mods[name] = made

	if p.at(pos) == "{" {
		inner := *p
		inner.dir = path.Join(p.dir, name)
		inner.items(made, pos+1, p.ends[pos]-1)

		return
	}

	if note.path != "" {
		return
	}

	below := path.Join(p.dir, name)
	for _, file := range []string{below + ".rt", below + ".rs", below + "/mod.rt", below + "/mod.rs"} {
		if p.crate.load(made, file, below) {
			return
		}
	}
}

func (p *parser) typ(scope *module, pos, end int) *typ {
	made := &typ{
		module: scope, name: p.at(pos + 1), methods: map[string][]*function{}, alias: nil,
		trait: p.at(pos) == wordTrait,
	}

	if p.at(pos) != wordType {
		return made
	}

	for spot := pos; spot < end; spot++ {
		if p.at(spot) == "=" {
			made.alias, _ = p.typePath(spot+1, end)

			break
		}
	}

	return made
}

func (p *parser) trait(scope *module, pos, end int) {
	made := p.typ(scope, pos, end)
	scope.types[made.name] = made
	generic := p.generics(pos + 2) //nolint:mnd // after trait and the name
	self := &owner{typ: made, generic: generic, path: nil, trait: true}

	for _, item := range p.members(scope, self, pos, end) {
		made.methods[item.name] = append(made.methods[item.name], item)
	}
}

func (p *parser) impl(scope *module, pos, end int) {
	spot := pos + 1
	generic := p.generics(spot)

	if p.at(spot) == "<" {
		spot = p.angles(spot)
	}

	name, spot := p.typePath(spot, end)
	self := &owner{typ: nil, generic: generic, path: name, trait: false}

	for ; spot < end && p.at(spot) != "{" && p.at(spot) != "where"; spot = p.ends[spot] {
		if p.at(spot) == wordFor && p.at(spot+1) != "<" {
			self.path, _ = p.typePath(spot+1, end)
			self.trait = true

			break
		}
	}

	p.crate.impls = append(p.crate.impls, implementation{
		scope: scope, owner: self, funcs: p.members(scope, self, pos, end),
	})
}

// typePath reads a type's path without its generics, and nothing for a tuple, slice or pointer.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (p *parser) typePath(pos, end int) ([]string, int) {
	for pos < end && (p.tokens[pos].kind == literal ||
		slices.Contains([]string{"&", wordMut, "dyn"}, p.at(pos))) {
		pos++
	}

	var out []string

	if p.at(pos) == "::" {
		out = append(out, "::")
		pos++
	}

	for pos < end && p.isWord(pos) {
		out = append(out, p.at(pos))
		pos++

		if p.at(pos) == "<" {
			pos = p.angles(pos)
		}

		if p.at(pos) != "::" {
			break
		}

		pos++
	}

	return out, pos
}

// generics names the type parameters that the angle bracket at pos opens.
func (p *parser) generics(pos int) map[string]bool {
	out := map[string]bool{}
	if p.at(pos) != "<" {
		return out
	}

	depth := 0

	for spot, end := pos, p.angles(pos); spot < end; spot = p.ends[spot] {
		switch p.at(spot) {
		case "<":
			depth++
		case ">":
			depth--
		default:
		}

		if depth == 1 && (p.at(spot) == "<" || p.at(spot) == ",") && p.isWord(spot+1) {
			out[p.at(spot+1)] = true
		}
	}

	return out
}

func (p *parser) angles(pos int) int {
	if pos >= len(p.tokens) {
		return pos
	}

	return p.source.angles[pos]
}

func (p *parser) members(scope *module, self *owner, pos, end int) []*function {
	for pos < end && p.at(pos) != "{" {
		pos = p.ends[pos]
	}

	var out []*function

	pos++

	for pos < end-1 {
		var note marks

		note, pos = p.attributes(pos)
		_, pos = p.head(pos)
		stop := p.itemEnd(pos, end-1)

		switch {
		case note.test:
		case p.at(pos) == "fn":
			made := p.function(scope, pos, stop, note.contract)
			made.owner = self
			out = append(out, made)
		default:
			p.leave(scope, pos, stop)
		}

		pos = max(stop, pos+1)
	}

	return out
}

func (p *parser) made(scope *module, name string) *function {
	made := &function{
		scope: newModule(p.crate, scope, ""), home: scope, owner: nil, source: p.source,
		bound: map[string]int{}, start: 0, signed: 0, generic: nil, name: name, holes: nil,
		body: span{from: 0, end: 0}, contract: false, claimable: false, requires: false,
		method: false,
	}
	p.crate.funcs = append(p.crate.funcs, made)

	return made
}

func (p *parser) constant(scope *module, pos, end int) {
	made := p.made(scope, "")
	made.body = span{from: pos + 1, end: end}
	p.body(made)
}

func (p *parser) function(scope *module, pos, end int, marked bool) *function {
	made := p.made(scope, p.at(pos+1))
	made.contract, made.claimable = marked, marked
	spot := pos + 2 //nolint:mnd // after fn and the name
	made.generic = p.generics(spot)

	for generic := range made.generic {
		made.hide(generic, pos)
	}

	if p.at(spot) == "<" {
		spot = p.angles(spot)
	}

	if p.at(spot) != "(" {
		return made
	}

	open := spot

	made.method = p.parameters(made, spot)

	for spot = p.ends[spot]; spot < end; spot = p.ends[spot] {
		if p.tokens[spot].kind == proof {
			made.contract = true
			made.claimable = made.claimable || p.at(spot) == wordEnsures
			made.requires = made.requires || p.at(spot) == wordRequires
		}

		if p.at(spot) == "{" {
			made.body = span{from: spot + 1, end: p.ends[spot] - 1}

			break
		}
	}

	signed := end
	if made.body.end > 0 {
		signed = made.body.from - 1
		p.body(made)
	}

	made.start, made.signed = pos, signed

	p.leave(made.scope, open, signed)

	return made
}

const selfWords = 5

func (p *parser) parameters(into *function, open int) bool {
	end := p.ends[open]
	for spot := open + 1; spot < end; spot++ {
		if p.isWord(spot) && p.at(spot+1) == ":" {
			into.bound[p.at(spot)] = open
		}
	}

	for spot := open + 1; spot < min(end, open+selfWords); spot++ {
		if p.at(spot) == wordSelf {
			return true
		}

		if p.at(spot) == "," || p.at(spot) == ":" {
			return false
		}
	}

	return false
}

func (p *parser) body(into *function) {
	// Only the project's own bodies are read for calls.
	if p.crate.pkg != nil {
		return
	}

	start, stated := true, 0

	for pos := into.body.from; pos < into.body.end; pos++ {
		if start && into.scope.depth < maxDepth {
			after := p.nested(into, pos)
			if after > pos {
				into.holes = append(into.holes, span{from: pos, end: after})
				pos = after - 1

				continue
			}
		}

		if p.at(pos) == wordLet && stated <= pos {
			stated = p.statement(pos, into.body.end)
		}

		p.bind(into, pos, stated)
		p.arm(into, pos)

		text := p.at(pos)
		start = text == ";" || text == "{" || text == "}"
	}
}

func (p *parser) nested(into *function, pos int) int {
	_, after := p.attributes(pos)
	_, spot := p.head(after)

	named := p.isWord(spot + 1)

	switch p.at(spot) {
	case wordUse, wordImpl, wordExtern:
		named = true
	case "macro_rules":
		stop := p.itemEnd(spot, into.body.end)
		p.leave(into.scope, spot, stop)

		return stop
	case "fn", "struct", "enum", wordTrait, wordMod, wordType, wordConst, wordStatic:
	default:
		return after
	}

	if !named {
		return after
	}

	if p.at(spot) == wordConst || p.at(spot) == wordStatic {
		name := spot + 1
		if p.at(name) == wordMut {
			name++
		}

		into.hide(p.at(name), into.body.from-1)
	}

	return p.item(into.scope, pos, into.body.end)
}

// arm notes the names in the pattern that ends at a match arm, which hide functions.
func (p *parser) arm(into *function, pos int) {
	if p.at(pos) != "=>" {
		return
	}

	const reach = 60

	for spot := pos - 1; spot >= max(into.body.from, pos-reach); spot-- {
		if p.at(spot) == ";" || p.at(spot) == "=>" {
			return
		}

		if p.namesValue(spot) && p.at(spot-1) != "." {
			into.hide(p.at(spot), spot-1)
		}
	}
}

// bind notes the names that let, for and closures give to values, which hide functions.
func (p *parser) bind(into *function, pos, stated int) {
	stop, known := map[string]string{wordLet: "=", wordFor: "in", "|": "|"}[p.at(pos)]
	if !known {
		return
	}

	from := pos
	if p.at(pos) == wordLet {
		from = stated
	}

	const reach = 60

	for spot := pos + 1; spot < min(into.body.end, pos+reach) && p.at(spot) != stop; spot++ {
		if p.at(spot) == ";" || p.at(spot) == "{" && stop == "|" {
			return
		}

		if p.namesValue(spot) {
			into.hide(p.at(spot), from)
		}
	}
}

func (f *function) hide(name string, from int) {
	first, bound := f.bound[name]
	if !bound || from < first {
		f.bound[name] = from
	}
}

func (p *parser) namesValue(pos int) bool {
	return p.isWord(pos) && p.at(pos-1) != "::" && p.at(pos+1) != "::" && p.at(pos+1) != "("
}

func (p *parser) statement(pos, end int) int {
	for pos < end && p.at(pos) != ";" && p.at(pos) != "{" {
		pos = p.ends[pos]
	}

	return pos
}

// tree reads a use declaration from pos and gives the place after it.
func (p *parser) tree(scope *module, from reference, pos int) int {
	for pos < len(p.tokens) {
		switch {
		case p.at(pos) == "*":
			scope.globs = add(scope.globs, from, maxGlobs)

			return pos + 1
		case p.at(pos) == "{":
			return p.group(scope, from, pos)
		case p.at(pos) == "::":
			if len(from.path) == 0 {
				from.path = []string{"::"}
			}

			pos++
		case p.isWord(pos):
			if len(from.path) < maxPath {
				from.path = append(from.path, p.at(pos))
			}

			pos++

			if p.at(pos) != "::" {
				return p.leaf(scope, from, pos)
			}
		default:
			return pos
		}
	}

	return pos
}

// group reads the braces of a use declaration and gives the place after them.
func (p *parser) group(scope *module, from reference, pos int) int {
	end := p.ends[pos]
	from.path = slices.Clip(from.path)

	for pos++; pos < end-1; pos++ {
		pos = p.tree(scope, from, pos)
	}

	return end
}

// add keeps each different use once, up to a limit.
func add(all []reference, one reference, limit int) []reference {
	same := func(old reference) bool {
		return old.public == one.public && slices.Equal(old.path, one.path)
	}
	if len(all) >= limit || slices.ContainsFunc(all, same) {
		return all
	}

	return append(all, one)
}

func (p *parser) leaf(scope *module, from reference, pos int) int {
	last := len(from.path) - 1
	if from.path[last] == wordSelf && last > 0 {
		from.path = from.path[:last]
		last--
	}

	name := from.path[last]

	if p.at(pos) == "as" {
		name = p.at(pos + 1)
		pos += 2
	}

	if !from.public {
		scope.hidden[name] = true
	}

	scope.uses[name] = add(scope.uses[name], from, maxUses)

	return pos
}

func plain(name string) string { return strings.ReplaceAll(name, "-", "_") }

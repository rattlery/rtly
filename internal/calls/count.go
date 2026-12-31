package calls

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

type counter struct {
	*universe

	rows   map[string]*Function
	owners map[string]*Package
	// open holds the place of each name in found.Open, and memo what a path was found to mean.
	open map[string]int
	memo map[asked]found
	// counted is the row of the last call that count took.
	counted string
	found   Found
}

type asked struct {
	scope *module
	self  *owner
	path  string
}

func (c *counter) find(scope *module, self *owner, names []string) found {
	key := asked{scope: scope, self: self, path: strings.Join(names, "::")}

	got, known := c.memo[key]
	if !known {
		c.steps = 0
		got = c.resolve(scope, self, names, map[step]bool{})
		c.memo[key] = got
	}

	return got
}

// outside counts the uses of packages in the code that no function body holds.
func (c *counter) outside(own []*crate) {
	for _, part := range looseCode(own) {
		unit := parser{source: part.source, crate: part.scope.crate, dir: ""}

		for pos := part.at.from; pos < part.at.end; pos++ {
			if unit.startsPath(pos) && unit.at(pos-1) != "." {
				pos = c.mention(&unit, part.scope, pos) - 1
			}
		}
	}
}

// looseCode lists that code by file, and that of a file in two crates once.
func looseCode(own []*crate) []loose {
	var all []loose

	for _, item := range own {
		if !item.test {
			all = append(all, item.loose...)
		}
	}

	slices.SortStableFunc(all, func(left, right loose) int {
		return cmp.Or(
			cmp.Compare(left.source.file, right.source.file),
			cmp.Compare(left.at.from, right.at.from),
		)
	})

	return slices.CompactFunc(all, func(left, right loose) bool {
		return left.source.file == right.source.file && left.at == right.at
	})
}

// missing tells whether a called path may name a function of a package that was not found.
func (f *found) missing(names []string) bool {
	return f.funcs == nil && f.typ == nil && f.lost && !constructor(names[len(names)-1])
}

// mention counts one path of loose code when it may reach a package, and gives the place after it.
func (c *counter) mention(unit *parser, scope *module, pos int) int {
	names, after := unit.callPath(pos)
	line := place(unit.source, pos)

	switch {
	case unit.invokes(after):
		c.macro(scope, names, line)
	case unit.at(after) != ":" && !slices.Contains(keywords(), names[0]):
		got := c.find(scope, nil, names)
		if dependency(got.funcs) != nil || unit.at(after) == "(" && got.missing(names) {
			c.lose(strings.Join(names, "::"), line)
		}
	default:
	}

	return max(after, pos+1)
}

func place(unit *source, pos int) string {
	return unit.file + ":" + strconv.Itoa(unit.tokens[pos].line)
}

func (p *parser) invokes(pos int) bool {
	return p.at(pos) == "!" && slices.Contains([]string{"(", "[", "{"}, p.at(pos+1))
}

func (c *counter) macro(scope *module, names []string, line string) {
	if c.fromPackage(scope, names) {
		c.lose(strings.Join(names, "::")+"!", line)
	}
}

// qualified counts <Type>::name, with or without a trait, when the brackets name a package.
func (c *counter) qualified(unit *parser, made *function, name string, pos int) {
	const reach = 40

	depth := 0

	for spot := pos - 1; spot >= max(made.body.from, pos-reach); spot-- {
		switch {
		case unit.at(spot) == ">":
			depth++
		case unit.at(spot) == "<":
			depth--
		case unit.isWord(spot) && unit.at(spot-1) != "::" && c.fromPackage(made.scope, []string{unit.at(spot)}):
			c.lose("<_>::"+name, place(made.source, pos))

			return
		default:
		}

		if depth == 0 {
			return
		}
	}
}

// value counts a function that is named without being called.
func (c *counter) value(unit *parser, made *function, names []string, pos int) {
	_, after := unit.callPath(pos)

	bound, local := made.bound[names[0]]
	if unit.at(after) == ":" || slices.Contains(keywords(), names[0]) ||
		slices.Contains([]string{wordLet, wordMut, "ref"}, unit.at(pos-1)) ||
		len(names) == 1 && local && pos > bound {
		return
	}

	if got := c.find(made.scope, made.owner, names); dependency(got.funcs) != nil {
		c.lose(strings.Join(names, "::"), place(made.source, pos))
	}
}

func (c *counter) scan(made *function) {
	unit := parser{source: made.source, crate: made.home.crate, dir: ""}
	holes := made.holes

	for pos := made.body.from; pos < made.body.end; {
		if len(holes) > 0 && pos >= holes[0].from {
			pos = max(pos, holes[0].end)
			holes = holes[1:]

			continue
		}

		pos = c.token(&unit, made, pos)
	}
}

func (c *counter) token(unit *parser, made *function, pos int) int {
	switch {
	case unit.at(pos) == "#" && (unit.at(pos+1) == "[" || unit.at(pos+1) == "!"):
		_, after := unit.attributes(pos)

		return after
	case unit.at(pos) == "." && unit.isWord(pos+1):
		c.methodCall(unit, pos+1)

		return pos + 2 //nolint:mnd // the dot and the name
	case unit.startsPath(pos):
		return c.path(unit, made, pos)
	default:
		return pos + 1
	}
}

// path reads one path of a function body and gives the place after it.
func (c *counter) path(unit *parser, made *function, pos int) int {
	names, after := unit.callPath(pos)

	switch {
	case names[0] == "::" && unit.at(pos-1) == ">":
		c.qualified(unit, made, names[len(names)-1], pos)
	case unit.invokes(after):
		c.macro(made.scope, names, place(made.source, pos))
	case unit.at(after) != "(":
		c.value(unit, made, names, pos)
	case !slices.Contains(keywords(), names[0]):
		c.counted = ""
		c.pathCall(made, names, pos)

		if c.counted != "" {
			c.use(unit, pos, after)
		}
	default:
	}

	return max(after, pos+1)
}

func (p *parser) startsPath(pos int) bool {
	return p.isWord(pos) || p.at(pos) == "::" && p.isWord(pos+1)
}

func keywords() []string {
	return []string{
		"if",
		"while",
		"match",
		"return",
		"in",
		wordLet,
		wordFor,
		"move",
		"else",
		"as",
		"where",
		"loop",
		"break",
		wordMut,
		"ref",
		"await",
		"yield",
		"dyn",
		wordImpl,
		"fn",
		wordUnsafe,
		wordAsync,
		wordPub,
	}
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (p *parser) callPath(pos int) ([]string, int) {
	var out []string

	if p.at(pos) == "::" {
		out = append(out, "::")
		pos++
	}

	for p.isWord(pos) {
		out = append(out, p.at(pos))
		pos++

		if p.at(pos) == "::" && p.at(pos+1) == "<" {
			pos = p.angles(pos + 1)
		}

		if p.at(pos) != "::" || !p.isWord(pos+1) {
			break
		}

		pos++
	}

	return out, pos
}

func (c *counter) methodCall(unit *parser, pos int) {
	after := pos + 1
	if unit.at(after) == "::" && unit.at(after+1) == "<" {
		after = unit.angles(after + 1)
	}

	if unit.at(after) != "(" {
		return
	}

	c.found.Methods++

	if c.offered[unit.at(pos)] {
		c.found.Similar++
	}
}

func (c *counter) pathCall(made *function, names []string, pos int) {
	line := place(made.source, pos)
	written := strings.Join(names, "::")

	if made.parameter(names) {
		if c.provided[names[len(names)-1]] {
			c.lose(written, line)
		}

		return
	}

	got := c.find(made.scope, made.owner, names)

	from, bound := made.bound[names[0]]
	if len(names) > 1 || !bound || pos <= from {
		c.settle(&got, names, line)
	} else if dependency(got.funcs) != nil {
		c.lose(written, line)
	}
}

func (c *counter) settle(got *found, names []string, line string) {
	switch {
	case got.funcs != nil && !got.lost:
		c.count(got.funcs, line)
	case got.funcs != nil, got.typ == nil && got.lost && !constructor(names[len(names)-1]):
		c.lose(strings.Join(names, "::"), line)
	default:
	}
}

// parameter tells whether a path starts at a type that only the caller knows.
func (f *function) parameter(names []string) bool {
	const associated = 2

	return len(names) > 1 && (f.generic[names[0]] || f.owner != nil && f.owner.generic[names[0]]) ||
		len(names) > associated && names[0] == "Self"
}

func dependency(funcs []*function) *Package {
	if len(funcs) == 0 {
		return nil
	}

	return funcs[0].home.crate.pkg
}

func (c *counter) lose(name, line string) {
	c.found.Lost++

	index, known := c.open[name]
	if !known {
		index = len(c.found.Open)
		c.open[name] = index
		c.found.Open = append(c.found.Open, Open{Name: name, First: line, Uses: 0})
	}

	c.found.Open[index].Uses++
}

func (c *counter) count(funcs []*function, line string) {
	pkg := dependency(funcs)
	if pkg == nil {
		return
	}

	target := funcs[0]
	// A claim names the file's module only, so covers leaves out inline modules and types.
	covers := target.source.modPath + "::" + target.name
	name := target.home.path + "::" + target.name

	if target.owner != nil && target.owner.typ != nil {
		name = target.home.path + "::" + target.owner.typ.name + "::" + target.name
	}

	key := pkg.Name + " " + name

	if c.rows[key] == nil {
		declaration := ""
		if len(funcs) == 1 {
			declaration = target.declaration()
		}

		c.owners[key] = pkg
		c.rows[key] = &Function{
			Name: name, Contract: Unread, First: line, covers: covers, Calls: 0,
			Declaration: declaration,
			shared:      len(funcs) > 1 || target.source.declared[target.name] > 1,
			written:     allWritten(funcs), claimable: target.claimable, Rechecked: false,
			Requires: target.requires,
			of:       pkg.Name + "@" + pkg.Version,
		}
	}

	c.rows[key].Calls++
	c.counted = key
}

func allWritten(funcs []*function) bool {
	return !slices.ContainsFunc(funcs, func(item *function) bool { return !item.contract })
}

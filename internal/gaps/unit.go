package gaps

import (
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/ide"
)

// unit is the file of one function, and what is compiled of it.
type unit struct {
	file      *ide.File
	named     map[string][]*ide.Item
	declared  map[string]bool
	functions map[string]*function
	source    *Source
	module    *ide.Item
	generic   []string
	reading   int
}

const maxText = 8192

func newUnit(source *Source) *unit {
	return &unit{
		file: source.file, named: source.named, declared: source.declared,
		functions: map[string]*function{}, source: source, module: nil, generic: nil, reading: 0,
	}
}

// defines says whether the file declares or imports the name.
func (u *unit) defines(name string) bool { return u.declared[name] }

// plainNames says that no name of the language stands for something else in this file.
func (u *unit) plainNames() bool {
	taken := make([]string, 0, maxText/maxWidth)
	taken = append(taken, "Option", wordSome, wordNone, "bool")

	for _, one := range numberTypes() {
		taken = append(taken, one.name)
	}

	return !slices.ContainsFunc(taken, func(name string) bool {
		return u.defines(name) || slices.Contains(u.generic, name)
	})
}

// only is the item of the kind that the bare name means in the function that is read.
func (u *unit) only(kind ide.Kind, name string) *ide.Item {
	need(!slices.ContainsFunc(u.file.Uses, func(one ide.Use) bool { return one.Name == name }))
	need(!slices.Contains(u.generic, name))

	var found *ide.Item

	for _, item := range u.named[name] {
		if item.Kind != kind || !u.bare(item) || item.Test || item.Ghost {
			continue
		}

		need(found == nil)
		found = item
	}

	need(found != nil)

	return found
}

// bare says that the item is one that its name alone means in the module of the function.
func (u *unit) bare(item *ide.Item) bool {
	return u.source.inside(item.At.Start) == u.module
}

func (u *unit) constant(name string) (*big.Int, *typ) {
	item := u.only(ide.Const, name)
	need(item.Whole.End-item.Whole.Start <= maxText)

	words := scan(u.file.Text[item.Whole.Start:item.Whole.End])
	words.attributes()
	words.visibility()
	words.want("const")
	need(words.next() == name)
	words.want(":")

	typed := words.typeName()
	need(typed.kind == kindInt)
	words.want("=")

	reader := &compiler{
		cursor:   words,
		unit:     u,
		result:   typed,
		locals:   nil,
		literals: nil,
		slots:    0,
		loops:    0,
	}
	negative := words.eat("-")
	amount, own := reader.literal(words.next())

	if negative {
		amount.Neg(amount)
	}

	unify(typed, own)
	words.want(";")
	need(words.done() && typed.holds(amount))

	return amount, typed
}

func (c *cursor) attributes() {
	for c.eat("#") {
		need(c.peek() == "[" && slices.Contains([]string{
			"total", "never_panics", "inline", "must_use", clauseTotalWhen, clausePanicsIf, "doc",
		}, c.ahead(1)))
		c.skip()
	}
}

func (c *cursor) visibility() {
	if c.eat("pub") && c.peek() == "(" {
		c.skip()
	}
}

// spelled writes out the tokens since from, without comments or line breaks.
func (c *cursor) spelled(from int) string {
	out := make([]string, 0, c.pos-from)

	for index := from; index < c.pos; index++ {
		if index > from && c.all[index-1].text == "," {
			out = append(out, " ")
		}

		out = append(out, c.all[index].text)
	}

	return strings.Join(out, "")
}

// header reads a function up to its contract, and gives the name of its result.
func (c *cursor) header(name string, into *function) string {
	c.attributes()
	c.visibility()
	c.eat("const")
	c.want("fn")
	need(c.next() == name)
	c.want("(")

	for !c.eat(")") {
		need(len(into.params) < maxWidth)
		into.mutable = append(into.mutable, c.eat("mut"))

		param := c.next()
		need(isName(param))
		c.want(":")

		into.names = append(into.names, param)

		from := c.pos
		into.params = append(into.params, c.typeName())
		into.written = append(into.written, c.spelled(from))

		if !c.eat(",") {
			c.want(")")

			break
		}
	}

	result, into2 := "result", plain(kindUnit)

	if c.eat("->") {
		if c.peek() == "(" && c.ahead(2) == ":" { //nolint:mnd // behind the bracket and the name
			c.pos++
			result = c.next()
			c.want(":")
			into2 = c.typeName()
			c.want(")")
		} else {
			into2 = c.typeName()
		}
	}

	into.result = into2

	need(c.done() || slices.Contains([]string{
		clauseRequires,
		clauseEnsures,
		clauseTotalWhen,
		clausePanicsIf,
		"ghost",
		"always",
		"canceled",
		"spec",
	}, c.peek()))

	return result
}

// function compiles the function of the name, once. It may call itself.
func (u *unit) function(name string) *function {
	if found, ok := u.functions[name]; ok {
		return found
	}

	item := u.only(ide.Func, name)
	out, _ := u.compile(item)

	return out
}

// compile reads the header and the body of a function, and gives the name of its result.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func (u *unit) compile(item *ide.Item) (*function, string) {
	need(item.Body.End > item.Body.Start && item.Whole.End-item.Whole.Start <= maxText)

	u.reading++
	need(u.reading <= maxWidth)

	defer func() { u.reading-- }()

	out := &function{
		body:    nil,
		result:  nil,
		params:  nil,
		names:   nil,
		mutable: nil,
		written: nil,
		slots:   0,
	}
	result := scan(u.file.Text[item.Whole.Start:item.Body.Start]).header(item.Name, out)
	// An associated function does not go by its bare name, so a call of that means another.
	if u.bare(item) {
		u.functions[item.Name] = out
	}

	reader := &compiler{
		cursor: scan(u.file.Text[item.Body.Start:item.Body.End]), unit: u, result: out.result,
		locals: nil, literals: nil, slots: 0, loops: 0,
	}
	for index, name := range out.names {
		reader.declare(name, out.params[index], out.mutable[index])
	}

	body := reader.block()
	unify(out.result, body.of)
	need(reader.done())

	for _, one := range reader.literals {
		need(one.of.holds(one.n))
	}

	out.body, out.slots = body.run, reader.slots

	return out, result
}

// run calls the function with a limit on turns, calls and time.
func run(
	called *function,
	inputs []value,
	until time.Time,
) (out value, panics, late bool) { //nolint:nonamedreturns // set on recover
	defer func() {
		switch got := recover().(type) {
		case nil:
		case trapped:
			panics = true
		case overrun:
			late = true
		default:
			panic(got)
		}
	}()

	return called.call(&machine{until: until, ticks: 0, calls: 0}, inputs), false, false
}

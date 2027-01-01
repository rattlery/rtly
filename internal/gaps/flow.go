package gaps

import (
	"math/big"
	"strings"
)

// body is a block of a loop, whose value is none.
func (c *compiler) body() eval {
	c.loops++
	defer func() { c.loops-- }()

	out := c.block()
	unify(plain(kindUnit), out.of)

	return out.run
}

func (c *compiler) condition() eval {
	out := c.expr()
	unify(plain(kindBool), out.of)

	return out.run
}

func (c *compiler) branch() term {
	c.enter()
	defer c.leave()

	c.want("if")

	if c.peek() == wordLet {
		return c.branchLet()
	}

	test := c.condition()
	then := c.block()
	other, of := c.otherwise(then.of)
	first := then.run

	return made(of, func(f *frame) value {
		if test(f).truth {
			return first(f)
		}

		return other(f)
	})
}

func (c *compiler) branchLet() term {
	c.want(wordLet)

	outer := len(c.locals)
	pattern := c.pattern()

	c.want("=")

	from := c.expr()
	matches := pattern(from.of)
	then := c.block()
	c.locals = c.locals[:outer]

	other, of := c.otherwise(then.of)
	run, first := from.run, then.run

	return made(of, func(f *frame) value {
		if matches(f, run(f)) {
			return first(f)
		}

		return other(f)
	})
}

// otherwise reads the else of an if, whose type the first branch fixes.
func (c *compiler) otherwise(then *typ) (eval, *typ) {
	if !c.eat("else") {
		unify(plain(kindUnit), then)

		return func(*frame) value { return group() }, plain(kindUnit)
	}

	var other term
	if c.peek() == "if" {
		other = c.branch()
	} else {
		other = c.block()
	}

	return other.run, unify(then, other.of)
}

type matcher func(*frame, value) bool

func (c *compiler) match() term {
	c.want("match")

	subject := c.expr()
	c.want("{")

	var (
		tests []matcher
		arms  []eval
	)

	typed := plain(kindNever)

	for !c.eat("}") {
		need(len(arms) < maxStatements)

		outer := len(c.locals)
		test := c.alternatives()(subject.of)

		c.want("=>")

		arm := c.expr()
		typed = unify(typed, arm.of)
		c.locals = c.locals[:outer]

		tests, arms = append(tests, test), append(arms, arm.run)

		if !c.eat(",") && c.peek() != "}" {
			need(c.all[c.pos-1].text == "}")
		}
	}

	from := subject.run

	return made(typed, func(f *frame) value {
		got := from(f)

		for index, test := range tests {
			if test(f, got) {
				return arms[index](f)
			}
		}

		panic(unsupported{})
	})
}

// alternatives reads patterns joined by "|". Only a single one may bind a name.
func (c *compiler) alternatives() func(*typ) matcher {
	all := []func(*typ) matcher{c.pattern()}

	for c.eat("|") {
		need(len(all) < maxWidth)
		all = append(all, c.pattern())
	}

	if len(all) == 1 {
		return all[0]
	}

	return func(of *typ) matcher {
		before := len(c.locals)
		tests := make([]matcher, len(all))

		for index := range all {
			tests[index] = all[index](of)
		}

		need(len(c.locals) == before)

		return func(f *frame, v value) bool {
			for _, test := range tests {
				if test(f, v) {
					return true
				}
			}

			return false
		}
	}
}

// pattern reads a pattern. It is tied to its names once the type it meets is known.
func (c *compiler) pattern() func(*typ) matcher {
	c.enter()
	defer c.leave()

	switch text := c.peek(); {
	case text == "(":
		return c.tuplePattern()
	case text == wordNone:
		return c.nonePattern()
	case text == wordSome:
		return c.somePattern()
	case text == wordTrue || text == wordFalse:
		return c.truthPattern()
	case numberAhead(text):
		return c.numberPattern()
	default:
		return c.namePattern()
	}
}

func numberAhead(text string) bool {
	return text == "-" || isNumber(text) || strings.HasPrefix(text, "b'")
}

func (c *compiler) nonePattern() func(*typ) matcher {
	c.want(wordNone)

	return func(of *typ) matcher {
		unify(of, compound(kindOption, plain(kindAny)))

		return func(_ *frame, v value) bool { return len(v.items) == 0 }
	}
}

func (c *compiler) somePattern() func(*typ) matcher {
	c.want(wordSome)
	c.want("(")

	inside := c.alternatives()
	c.want(")")

	return func(of *typ) matcher {
		found := of.final()
		need(found.kind == kindOption)

		test := inside(found.elems[0])

		return func(f *frame, v value) bool { return len(v.items) == 1 && test(f, v.items[0]) }
	}
}

func (c *compiler) truthPattern() func(*typ) matcher {
	said := c.next() == wordTrue

	return func(of *typ) matcher {
		unify(plain(kindBool), of)

		return func(_ *frame, v value) bool { return v.truth == said }
	}
}

func (c *compiler) tuplePattern() func(*typ) matcher {
	c.want("(")

	var parts []func(*typ) matcher

	for !c.eat(")") {
		need(len(parts) < maxWidth)
		parts = append(parts, c.alternatives())

		if !c.eat(",") {
			c.want(")")

			break
		}
	}

	return func(of *typ) matcher {
		found := of.final()
		need(found.kind == kindTuple && len(found.elems) == len(parts))

		tests := make([]matcher, len(parts))
		for index := range parts {
			tests[index] = parts[index](found.elems[index])
		}

		return func(f *frame, v value) bool {
			for index, test := range tests {
				if !test(f, v.items[index]) {
					return false
				}
			}

			return true
		}
	}
}

func (c *compiler) bounds() (*big.Int, *typ) {
	negative := c.eat("-")
	text := c.next()

	if amount, ok := byteLiteral(text); ok {
		need(!negative)

		return big.NewInt(amount), intType(8, false) //nolint:mnd // a byte
	}

	need(isNumber(text))

	amount, typed := c.literal(text)
	if negative {
		amount.Neg(amount)
	}

	c.literals = append(c.literals, literalUse{of: typed, n: amount})

	return amount, typed
}

func (c *compiler) numberPattern() func(*typ) matcher {
	low, first := c.bounds()
	high, second := low, first

	if c.eat(wordThrough) {
		high, second = c.bounds()
	}

	return func(of *typ) matcher {
		need(of.integer())
		unify(of, first)
		unify(of, second)

		return func(_ *frame, v value) bool { return v.n.Cmp(low) >= 0 && v.n.Cmp(high) <= 0 }
	}
}

func (c *compiler) namePattern() func(*typ) matcher {
	mutable := c.eat("mut")
	name := c.next()
	need(name == "_" || isName(name) && name[0] >= 'a' && c.peek() != "::" && !c.unit.defines(name))

	return func(of *typ) matcher {
		if name == "_" {
			return func(*frame, value) bool { return true }
		}

		slot := c.declare(name, of, mutable)

		return func(f *frame, v value) bool {
			f.vars[slot] = v

			return true
		}
	}
}

func (c *compiler) repeat() term {
	switch c.next() {
	case wordWhile:
		need(c.peek() != wordLet)

		return whileLoop(c.condition(), c.body())
	case wordLoop:
		return whileLoop(func(*frame) value { return truth(true) }, c.body())
	default:
		return c.forLoop()
	}
}

func whileLoop(test, turn eval) term {
	return made(plain(kindUnit), func(f *frame) value {
		for {
			f.machine.tick()

			if !test(f).truth || !loop(func() { turn(f) }) {
				return group()
			}
		}
	})
}

// forLoop goes over a range of numbers or the items of a slice.
func (c *compiler) forLoop() term {
	outer := len(c.locals)
	c.eat("&")
	pattern := c.pattern()

	c.want("in")

	first := c.expr()

	var items func(*frame, func(value) bool)

	var typed *typ

	switch {
	case c.peek() == ".." || c.peek() == wordThrough:
		limit := -1
		if c.next() == wordThrough {
			limit = 0
		}

		last := c.expr()
		need(first.of.integer() && last.of.integer())
		typed = unify(first.of, last.of)
		items = counting(first.run, last.run, limit)
	case c.peek() == "." || c.peek() != "{":
		giveUp()
	default:
		list := first.of.final()
		need(list.kind == kindSlice)

		typed, items = list.elems[0], walking(first.run)
	}

	matches := pattern(typed)
	turn := c.body()
	c.locals = c.locals[:outer]

	return made(plain(kindUnit), func(f *frame) value {
		items(f, func(v value) bool {
			f.machine.tick()
			matches(f, v)

			return loop(func() { turn(f) })
		})

		return group()
	})
}

// counting goes up while the comparison with the end stays at the limit or below.
func counting(from, to eval, limit int) func(*frame, func(value) bool) {
	return func(f *frame, turn func(value) bool) {
		spot, end := from(f).n, to(f).n

		for {
			if spot.Cmp(end) > limit || !turn(number(spot)) {
				return
			}

			spot = new(big.Int).Add(spot, big.NewInt(1))
		}
	}
}

func walking(from eval) func(*frame, func(value) bool) {
	return func(f *frame, turn func(value) bool) {
		for _, one := range from(f).items {
			if !turn(one) {
				return
			}
		}
	}
}

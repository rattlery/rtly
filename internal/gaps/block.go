package gaps

import (
	"slices"
	"strings"
)

const maxStatements = 200

func blockLike(text string) bool {
	switch text {
	case "{", "if", "match", wordWhile, wordLoop, "for":
		return true
	default:
		return false
	}
}

// block reads statements up to the closing brace and gives the value of the last.
func (c *compiler) block() term {
	c.enter()
	defer c.leave()

	c.want("{")

	outer := len(c.locals)

	var steps []eval

	last := made(plain(kindUnit), func(*frame) value { return group() })
	left := false

	for !c.eat("}") {
		need(len(steps) < maxStatements)

		step, tail := c.statement()
		if tail {
			last = step

			c.want("}")

			break
		}

		left = left || step.of.final().kind == kindNever
		steps = append(steps, step.run)
	}

	c.locals = c.locals[:outer]

	of, end := last.of, last.run
	if left && of.final().kind == kindUnit {
		of = plain(kindNever)
	}

	return made(of, func(f *frame) value {
		for _, step := range steps {
			step(f)
		}

		return end(f)
	})
}

// statement reads one statement, and says whether it is the value of the block.
func (c *compiler) statement() (term, bool) {
	switch {
	case c.eat(";"):
		return made(plain(kindUnit), func(*frame) value { return group() }), false
	case c.peek() == wordLet:
		return c.let(), false
	case blockLike(c.peek()):
		// Rust ends such a statement at its brace, so no operator may follow.
		one := c.primary()
		need(c.peek() != "." && c.peek() != "?")

		if c.peek() == "}" {
			return one, true
		}

		unify(plain(kindUnit), one.of)
		c.eat(";")

		return one, false
	default:
		return c.simple()
	}
}

func (c *compiler) simple() (term, bool) {
	one := c.expr()

	switch symbol := c.peek(); {
	case symbol == "}":
		return one, true
	case symbol == "=" || compoundOp(symbol) != "":
		c.pos++

		return c.assign(one, symbol), false
	default:
		c.want(";")

		return one, false
	}
}

func compoundOp(symbol string) string {
	cut, found := strings.CutSuffix(symbol, "=")
	if found && !slices.Contains([]string{"", "=", "!", "<", ">"}, cut) {
		return cut
	}

	return ""
}

func (c *compiler) assign(target term, op string) term {
	need(target.slot >= 0 && c.mutable(target.slot))

	from := c.expr()
	if op != "=" {
		from = c.combine(compoundOp(op), target, from)
	}

	unify(target.of, from.of)
	c.want(";")

	slot, run := target.slot, from.run

	return made(plain(kindUnit), func(f *frame) value {
		f.vars[slot] = run(f)

		return group()
	})
}

func (c *compiler) mutable(slot int) bool {
	for _, one := range c.locals {
		if one.slot == slot {
			return one.mutable
		}
	}

	return false
}

func (c *compiler) let() term {
	c.want(wordLet)

	shape := c.shape()

	var stated *typ

	if c.eat(":") {
		stated = c.typeName()
	}

	c.want("=")

	from := c.expr()
	if stated != nil {
		unify(stated, from.of)
	}

	bindTo := shape(from.of)

	c.want(";")

	run := from.run

	return made(plain(kindUnit), func(f *frame) value {
		bindTo(f, run(f))

		return group()
	})
}

type binder func(*frame, value)

// shape reads the left of a let. Its names are declared once the type of the right is known.
func (c *compiler) shape() func(*typ) binder {
	c.enter()
	defer c.leave()

	if c.eat("(") {
		var parts []func(*typ) binder

		for !c.eat(")") {
			need(len(parts) < maxWidth)
			parts = append(parts, c.shape())

			if !c.eat(",") {
				c.want(")")

				break
			}
		}

		return tupleShape(parts)
	}

	mutable := c.eat("mut")
	name := c.next()
	need(name == "_" || isName(name))

	return func(of *typ) binder {
		if name == "_" {
			return func(*frame, value) {}
		}

		slot := c.declare(name, of, mutable)

		return func(f *frame, v value) { f.vars[slot] = v }
	}
}

func tupleShape(parts []func(*typ) binder) func(*typ) binder {
	return func(of *typ) binder {
		found := of.final()
		need(found.kind == kindTuple && len(found.elems) == len(parts))

		binds := make([]binder, len(parts))
		for index := range parts {
			binds[index] = parts[index](found.elems[index])
		}

		return func(f *frame, v value) {
			for index := range binds {
				binds[index](f, v.items[index])
			}
		}
	}
}

func isName(text string) bool {
	return text != "" && (text[0] == '_' || text[0] >= 'a' && text[0] <= 'z' ||
		text[0] >= 'A' && text[0] <= 'Z')
}

// typeName reads a type that is written.
func (c *cursor) typeName() *typ {
	c.enter()
	defer c.leave()

	switch text := c.next(); text {
	case "&":
		need(c.peek() != "mut" && !strings.HasPrefix(c.peek(), "'"))

		if c.eat("[") {
			inside := c.typeName()
			c.want("]")

			return referred(compound(kindSlice, inside))
		}

		return referred(c.typeName())
	case "(":
		if c.eat(")") {
			return plain(kindUnit)
		}

		var parts []*typ

		for !c.eat(")") {
			need(len(parts) < maxWidth)
			parts = append(parts, c.typeName())

			if !c.eat(",") {
				c.want(")")

				break
			}
		}

		need(len(parts) > 1)

		return compound(kindTuple, parts...)
	case "Option":
		c.want("<")

		inside := c.typeName()
		c.closeAngle()

		return compound(kindOption, inside)
	default:
		of, ok := named(text)
		need(ok)

		return of
	}
}

// closeAngle takes one ">", also the first of a ">>".
func (c *cursor) closeAngle() {
	if c.peek() == ">>" {
		c.all[c.pos].text = ">"

		return
	}

	c.want(">")
}

func referred(of *typ) *typ {
	out := *of
	out.ref = true

	return &out
}

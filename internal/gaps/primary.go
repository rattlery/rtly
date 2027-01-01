package gaps

func (c *compiler) primary() term {
	text := c.peek()

	switch text {
	case "(":
		return c.parens()
	case "{":
		return c.block()
	case "if":
		return c.branch()
	case "match":
		return c.match()
	case wordWhile, wordLoop, "for":
		return c.repeat()
	case "return", "break", "continue":
		return c.leaving()
	case wordTrue, wordFalse:
		said := c.next() == wordTrue

		return made(plain(kindBool), func(*frame) value { return truth(said) })
	case wordNone, wordSome:
		return c.option()
	default:
		return c.word()
	}
}

func (c *compiler) option() term {
	if c.eat(wordNone) {
		return made(compound(kindOption, plain(kindAny)), func(*frame) value { return group() })
	}

	c.want(wordSome)
	c.want("(")

	inside := c.expr()
	c.want(")")

	from := inside.run

	return made(compound(kindOption, inside.of), func(f *frame) value { return group(from(f)) })
}

func (c *compiler) word() term {
	found := c.take()

	if found.literal {
		return c.constantText(found.text)
	}

	if c.peek() == "!" {
		return c.assertion(found.text)
	}

	if c.eat("::") {
		return c.associated(found.text)
	}

	if one, ok := c.find(found.text); ok {
		need(c.peek() != "(")

		slot := one.slot

		return term{of: one.of, slot: slot, run: func(f *frame) value { return f.vars[slot] }}
	}

	if c.eat("(") {
		return c.callTo(found.text)
	}

	n, of := c.unit.constant(found.text)

	return made(of, func(*frame) value { return number(n) })
}

func (c *compiler) constantText(text string) term {
	if n, ok := byteLiteral(text); ok {
		of := intType(8, false) //nolint:mnd // a byte

		return made(of, func(*frame) value { return whole(n) })
	}

	need(isNumber(text))

	n, of := c.literal(text)
	c.literals = append(c.literals, literalUse{of: of, n: n})

	return made(of, func(*frame) value { return number(n) })
}

// associated is a word behind a number type, such as u32::MAX.
func (c *compiler) associated(owner string) term {
	typed, ok := named(owner)
	need(ok && typed.kind == kindInt)

	low, high := typed.width()

	switch c.next() {
	case "MAX":
		return made(typed, func(*frame) value { return number(high) })
	case "MIN":
		return made(typed, func(*frame) value { return number(low) })
	case "from":
		c.want("(")

		inside := c.expr()
		c.want(")")

		source := inside.of.final()
		need(source.kind == kindInt || source.kind == kindBool)

		from := inside.run

		if source.kind == kindBool {
			return made(typed, func(f *frame) value {
				return whole(map[bool]int64{true: 1}[from(f).truth])
			})
		}

		least, most := source.width()
		need(typed.holds(least) && typed.holds(most))

		return made(typed, from)
	default:
		giveUp()

		return made(typed, nil)
	}
}

// assertion is assert!, which can panic, or prove!, which does not run.
func (c *compiler) assertion(name string) term {
	c.want("!")
	need(!c.unit.defines(name))

	switch name {
	case "prove":
		c.skip()

		return made(plain(kindUnit), func(*frame) value { return group() })
	case "assert", "debug_assert":
		c.want("(")

		said := c.expr()
		unify(plain(kindBool), said.of)
		c.want(")")

		from := said.run

		return made(plain(kindUnit), func(f *frame) value {
			if !from(f).truth {
				trap()
			}

			return group()
		})
	default:
		giveUp()

		return made(plain(kindUnit), nil)
	}
}

func (c *compiler) callTo(name string) term {
	called := c.unit.function(name)

	var args []eval

	for index := 0; !c.eat(")"); index++ {
		need(index < len(called.params))

		one := c.expr()
		unify(called.params[index], one.of)
		args = append(args, one.run)

		if !c.eat(",") {
			c.want(")")

			break
		}
	}

	need(len(args) == len(called.params))

	return made(called.result, func(outer *frame) value {
		got := make([]value, len(args))
		for index := range args {
			got[index] = args[index](outer)
		}

		return called.call(outer.machine, got)
	})
}

func (c *compiler) parens() term {
	c.want("(")

	if c.eat(")") {
		return made(plain(kindUnit), func(*frame) value { return group() })
	}

	first := c.expr()
	if c.eat(")") {
		return made(first.of, first.run)
	}

	kinds, runs := []*typ{first.of}, []eval{first.run}

	for c.eat(",") && c.peek() != ")" {
		need(len(runs) < maxWidth)

		one := c.expr()
		kinds, runs = append(kinds, one.of), append(runs, one.run)
	}

	c.want(")")

	return made(compound(kindTuple, kinds...), func(f *frame) value {
		got := make([]value, len(runs))
		for index := range runs {
			got[index] = runs[index](f)
		}

		return group(got...)
	})
}

func (c *compiler) leaving() term {
	switch c.next() {
	case "return":
		from := func(*frame) value { return group() }

		if c.peek() != ";" && c.peek() != "}" && c.peek() != "," {
			one := c.expr()
			unify(c.result, one.of)
			from = one.run
		} else {
			unify(c.result, plain(kindUnit))
		}

		return made(
			plain(kindNever),
			func(f *frame) value { panic(jump{with: from(f), kind: jumpReturn}) },
		)
	case "break":
		need(c.loops > 0 && (c.peek() == ";" || c.peek() == "}" || c.peek() == ","))

		return made(
			plain(kindNever),
			func(*frame) value { panic(jump{with: group(), kind: jumpBreak}) },
		)
	default:
		need(c.loops > 0)

		return made(plain(kindNever), func(*frame) value {
			panic(jump{with: group(), kind: jumpContinue})
		})
	}
}

package gaps

import (
	"math/big"
	"strconv"
)

func (c *compiler) postfix() term {
	out := c.primary()

	for turns := 0; ; turns++ {
		need(turns < maxDepth)

		switch c.peek() {
		case ".":
			c.pos++
			out = c.member(out)
		case "[":
			c.pos++
			out = c.index(out)
		case "?":
			c.pos++
			out = c.try(out)
		default:
			return out
		}
	}
}

// try is the "?" on an option, in a function that gives one.
func (c *compiler) try(of term) term {
	found, gives := of.of.final(), c.result.final()
	need(found.kind == kindOption && gives.kind == kindOption)

	from := of.run

	return made(found.elems[0], func(f *frame) value {
		got := from(f)
		if len(got.items) == 0 {
			panic(jump{with: group(), kind: jumpReturn})
		}

		return got.items[0]
	})
}

func (c *compiler) index(of term) term {
	list := of.of.final()
	need(list.kind == kindSlice)

	from := of.run

	var low, high eval

	if c.peek() != ".." {
		first := c.expr()
		unify(intType(wordBits, false), first.of)
		low = first.run
	}

	if c.eat("..") {
		if c.peek() != "]" {
			second := c.expr()
			unify(intType(wordBits, false), second.of)
			high = second.run
		}

		c.want("]")

		return made(list, func(f *frame) value {
			items := from(f).items
			start, end := bound(f, low, 0, len(items)), bound(f, high, len(items), len(items))

			if start > end {
				trap()
			}

			return group(items[start:end]...)
		})
	}

	c.want("]")
	need(low != nil)

	return made(list.elems[0], func(f *frame) value {
		items := from(f).items
		spot := bound(f, low, 0, len(items))

		if spot >= len(items) {
			trap()
		}

		return items[spot]
	})
}

// bound is a place in a slice of n items, or otherwise where none is written.
func bound(f *frame, at eval, otherwise, amount int) int {
	if at == nil {
		return otherwise
	}

	found := at(f).n
	if found.Cmp(big.NewInt(int64(amount))) > 0 {
		trap()
	}

	return int(found.Int64())
}

func (c *compiler) member(typed term) term {
	name := c.next()
	if isNumber(name) {
		return c.field(typed, name)
	}

	need(!c.unit.ownMethod(name))

	c.want("(")

	var args []term

	for !c.eat(")") {
		need(len(args) < maxWidth)
		args = append(args, c.expr())

		if !c.eat(",") {
			c.want(")")

			break
		}
	}

	switch found := typed.of.final(); found.kind {
	case kindInt, kindNumber:
		return c.numberMethod(typed, name, args)
	case kindSlice:
		return sliceMethod(typed, name, args)
	case kindOption:
		return optionMethod(typed, name, args)
	case kindAny, kindBool, kindUnit, kindNever, kindTuple:
		giveUp()

		return typed
	default:
		return typed
	}
}

func (*compiler) field(of term, name string) term {
	found := of.of.final()
	at, err := strconv.Atoi(name)
	need(err == nil && found.kind == kindTuple && at >= 0 && at < len(found.elems))

	from := of.run

	return made(found.elems[at], func(f *frame) value { return from(f).items[at] })
}

func (*compiler) numberMethod(of term, name string, args []term) term {
	need(len(args) == 1)

	kind, from, other := of.of, of.run, args[0].run

	if name == "pow" || name == "checked_pow" {
		unify(intType(32, false), args[0].of) //nolint:mnd // the exponent is a u32

		if name == "checked_pow" {
			return checkedPower(kind, raiser(kind, from, other))
		}

		return plainPower(kind, raiser(kind, from, other))
	}

	kind = unify(kind, args[0].of)
	run := numberMethods(name)
	need(run != nil)

	gives := kind
	if found, ok := checkedOf(name); ok {
		gives = compound(kindOption, kind)

		return made(gives, func(f *frame) value {
			left, right := from(f).n, other(f).n
			out, possible := arithmetic(found, left, right)

			if !possible || !kind.holds(out) ||
				found == "%" && !kind.holds(new(big.Int).Quo(left, right)) {
				return group()
			}

			return group(number(out))
		})
	}

	return made(gives, func(f *frame) value { return run(kind, from(f).n, other(f).n) })
}

func checkedOf(name string) (string, bool) {
	out, ok := map[string]string{
		"checked_add": "+", "checked_sub": "-", "checked_mul": "*",
		"checked_div": "/", "checked_rem": "%",
	}[name]

	return out, ok
}

type numberRun func(of *typ, left, right *big.Int) value

func numberMethods(name string) numberRun {
	with := func(op string, then func(*typ, *big.Int) value) numberRun {
		return func(of *typ, left, right *big.Int) value {
			out, ok := arithmetic(op, left, right)
			need(ok)

			return then(of, out)
		}
	}
	pick := func(sign int) numberRun {
		return func(_ *typ, left, right *big.Int) value {
			if left.Cmp(right) == sign {
				return number(left)
			}

			return number(right)
		}
	}
	checked := func(*typ, *big.Int, *big.Int) value { return group() }

	return map[string]numberRun{
		"wrapping_add": with("+", wrap), "wrapping_sub": with("-", wrap),
		"wrapping_mul": with("*", wrap), "saturating_add": with("+", clamp),
		"saturating_sub": with("-", clamp), "saturating_mul": with("*", clamp),
		"min": pick(-1), "max": pick(1),
		"checked_add": checked, "checked_sub": checked, "checked_mul": checked,
		"checked_div": checked, "checked_rem": checked,
	}[name]
}

// raiser gives a power, and whether it fits the type.
func raiser(typed *typ, base, exponent eval) func(*frame) (*big.Int, bool) {
	return func(f *frame) (*big.Int, bool) {
		amount, distance := base(f).n, exponent(f).n
		// A base of -1, 0 or 1 stays small for any exponent. Others overflow past 64.
		if amount.CmpAbs(big.NewInt(1)) <= 0 {
			turns := new(big.Int).And(distance, big.NewInt(1))
			if turns.Sign() == 0 && distance.Sign() != 0 {
				turns = big.NewInt(wordBits)
			}

			return new(big.Int).Exp(amount, turns, nil), true
		}

		if distance.Cmp(big.NewInt(wordBits)) > 0 {
			return nil, false
		}

		out := new(big.Int).Exp(amount, distance, nil)

		return out, typed.holds(out)
	}
}

func plainPower(of *typ, raise func(*frame) (*big.Int, bool)) term {
	return made(of, func(f *frame) value {
		out, ok := raise(f)
		if !ok {
			trap()
		}

		return number(out)
	})
}

func checkedPower(of *typ, raise func(*frame) (*big.Int, bool)) term {
	return made(compound(kindOption, of), func(f *frame) value {
		out, ok := raise(f)
		if !ok {
			return group()
		}

		return group(number(out))
	})
}

func sliceMethod(typed term, name string, args []term) term {
	from, list := typed.run, typed.of.final()

	switch name + "/" + strconv.Itoa(len(args)) {
	case "len/0":
		return made(
			intType(wordBits, false),
			func(f *frame) value { return whole(int64(len(from(f).items))) },
		)
	case "is_empty/0":
		return made(plain(kindBool), func(f *frame) value { return truth(len(from(f).items) == 0) })
	case "iter/0":
		return made(list, from)
	case "get/1":
		unify(intType(wordBits, false), args[0].of)

		at := args[0].run

		return made(compound(kindOption, list.elems[0]), func(f *frame) value {
			items, place := from(f).items, at(f).n
			if place.Cmp(big.NewInt(int64(len(items)))) >= 0 {
				return group()
			}

			return group(items[place.Int64()])
		})
	default:
		giveUp()

		return typed
	}
}

func optionMethod(typed term, name string, args []term) term {
	from, inside := typed.run, typed.of.final().elems[0]

	switch name + "/" + strconv.Itoa(len(args)) {
	case "is_some/0":
		return made(plain(kindBool), func(f *frame) value { return truth(len(from(f).items) == 1) })
	case "is_none/0":
		return made(plain(kindBool), func(f *frame) value { return truth(len(from(f).items) == 0) })
	case "unwrap/0":
		return made(inside, func(f *frame) value {
			got := from(f)
			if len(got.items) == 0 {
				trap()
			}

			return got.items[0]
		})
	case "unwrap_or/1":
		other := args[0].run

		return made(unify(inside, args[0].of), func(f *frame) value {
			got, or := from(f), other(f)
			if len(got.items) == 0 {
				return or
			}

			return got.items[0]
		})
	default:
		giveUp()

		return typed
	}
}

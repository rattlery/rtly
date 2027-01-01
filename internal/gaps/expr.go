package gaps

import (
	"math/big"
	"slices"
	"strings"
)

// term is a compiled expression with its type. slot is its variable where it is one, else -1.
type term struct {
	run  eval
	of   *typ
	slot int
}

func made(of *typ, run eval) term { return term{run: run, of: of, slot: -1} }

type local struct {
	of      *typ
	name    string
	slot    int
	mutable bool
}

type literalUse struct {
	of *typ
	n  *big.Int
}

// compiler reads the body of one function, and gives each expression its type.
type compiler struct {
	*cursor

	unit     *unit
	result   *typ
	locals   []local
	literals []literalUse
	slots    int
	loops    int
}

func (c *compiler) declare(name string, of *typ, mutable bool) int {
	c.locals = append(c.locals, local{of: of, name: name, slot: c.slots, mutable: mutable})
	c.slots++

	return c.slots - 1
}

func (c *compiler) find(name string) (local, bool) {
	for _, one := range slices.Backward(c.locals) {
		if one.name == name {
			return one, true
		}
	}

	return local{of: nil, name: "", slot: 0, mutable: false}, false
}

func binary() [][]string {
	return [][]string{
		{"||"},
		{"&&"},
		{"==", "!=", "<", ">", "<=", ">="},
		{"|"},
		{"^"},
		{"&"},
		{"<<", ">>"},
		{"+", "-"},
		{"*", "/", "%"},
	}
}

const comparisons = 2

func (c *compiler) expr() term {
	c.enter()
	defer c.leave()

	return c.level(0)
}

func (c *compiler) level(spot int) term {
	if spot == len(binary()) {
		return c.cast()
	}

	left := c.level(spot + 1)

	for turns := 0; slices.Contains(binary()[spot], c.peek()); turns++ {
		// Comparisons do not chain.
		need(turns < maxDepth && (spot != comparisons || turns == 0))

		op := c.next()
		left = c.combine(op, left, c.level(spot+1))
	}

	return left
}

func (c *compiler) combine(symbol string, left, right term) term {
	first, second := left.run, right.run

	switch symbol {
	case "||", "&&":
		unify(plain(kindBool), left.of)
		unify(plain(kindBool), right.of)

		stop := symbol == "||"

		return made(plain(kindBool), func(f *frame) value {
			if first(f).truth == stop {
				return truth(stop)
			}

			return truth(second(f).truth)
		})
	case "==", "!=":
		unify(left.of, right.of)

		wanted := symbol == "=="

		return made(plain(kindBool), func(f *frame) value {
			return truth(first(f).equal(second(f)) == wanted)
		})
	case "<", ">", "<=", ">=":
		need(left.of.integer() && right.of.integer())
		unify(left.of, right.of)

		return made(plain(kindBool), func(f *frame) value {
			return truth(ordered(symbol, first(f).n.Cmp(second(f).n)))
		})
	default:
		return c.operate(symbol, left, right)
	}
}

func ordered(op string, sign int) bool {
	switch op {
	case "<":
		return sign < 0
	case ">":
		return sign > 0
	case "<=":
		return sign <= 0
	default:
		return sign >= 0
	}
}

func (*compiler) operate(symbol string, left, right term) term {
	first, second := left.run, right.run

	switch symbol {
	case "<<", ">>":
		need(left.of.integer() && right.of.integer())

		typed := left.of

		return made(
			typed,
			func(f *frame) value { return shift(symbol, typed, first(f).n, second(f).n) },
		)
	case "&", "|", "^":
		typed := unify(left.of, right.of)
		if typed.final().kind == kindBool {
			return made(typed, func(f *frame) value {
				return truth(bitBool(symbol, first(f).truth, second(f).truth))
			})
		}

		need(typed.integer())

		return made(
			typed,
			func(f *frame) value { return number(bitNumber(symbol, first(f).n, second(f).n)) },
		)
	default:
		need(left.of.integer() && right.of.integer())

		typed := unify(left.of, right.of)

		return made(typed, func(f *frame) value {
			low, high := first(f).n, second(f).n
			// The smallest number by -1 panics also for the rest of the division.
			if symbol == "%" && high.Sign() != 0 {
				fit(typed, new(big.Int).Quo(low, high))
			}

			out, ok := arithmetic(symbol, low, high)
			if !ok {
				trap()
			}

			return fit(typed, out)
		})
	}
}

func shift(symbol string, typed *typ, amount, distance *big.Int) value {
	bits, _ := typed.bitsNow()
	if distance.Sign() < 0 || distance.Cmp(big.NewInt(int64(bits))) >= 0 {
		trap()
	}

	places := uint(distance.Uint64())
	if symbol == "<<" {
		return wrap(typed, new(big.Int).Lsh(amount, places))
	}

	return number(new(big.Int).Rsh(amount, places))
}

func bitBool(op string, left, right bool) bool {
	switch op {
	case "&":
		return left && right
	case "|":
		return left || right
	default:
		return left != right
	}
}

func bitNumber(op string, left, right *big.Int) *big.Int {
	switch op {
	case "&":
		return new(big.Int).And(left, right)
	case "|":
		return new(big.Int).Or(left, right)
	default:
		return new(big.Int).Xor(left, right)
	}
}

func (c *compiler) cast() term {
	out := c.unary()

	for turns := 0; c.eat("as"); turns++ {
		need(turns < maxDepth)

		target, ok := named(c.next())
		need(ok && target.kind == kindInt)

		from := out.run

		switch out.of.final().kind {
		case kindBool:
			out = made(
				target,
				func(f *frame) value { return whole(map[bool]int64{true: 1}[from(f).truth]) },
			)
		case kindInt, kindNumber:
			out = made(target, func(f *frame) value { return wrap(target, from(f).n) })
		case kindAny, kindUnit, kindNever, kindTuple, kindOption, kindSlice:
			giveUp()
		default:
		}
	}

	return out
}

func (c *compiler) unary() term {
	c.enter()
	defer c.leave()

	switch c.peek() {
	case "!":
		c.pos++

		return c.not(c.unary())
	case "-":
		c.pos++

		return c.negate()
	case "*":
		c.pos++

		return c.unary()
	case "&", "&&":
		// A shared reference is its value. A mutable one is not followed.
		c.pos++
		need(c.peek() != "mut")

		return c.unary()
	default:
		return c.postfix()
	}
}

func (*compiler) not(operand term) term {
	from := operand.run
	if operand.of.final().kind == kindBool {
		return made(operand.of, func(f *frame) value { return truth(!from(f).truth) })
	}

	need(operand.of.integer())

	kind := operand.of

	return made(kind, func(f *frame) value { return wrap(kind, new(big.Int).Not(from(f).n)) })
}

func (c *compiler) negate() term {
	if c.peek() != "" && isNumber(c.peek()) {
		n, of := c.literal(c.next())
		n.Neg(n)
		c.literals = append(c.literals, literalUse{of: of, n: n})

		return made(of, func(*frame) value { return number(n) })
	}

	of := c.unary()
	need(of.of.integer())

	from, kind := of.run, of.of
	c.literals = append(c.literals, literalUse{of: kind, n: big.NewInt(-1)})

	return made(kind, func(f *frame) value { return fit(kind, new(big.Int).Neg(from(f).n)) })
}

func isNumber(text string) bool { return text != "" && text[0] >= '0' && text[0] <= '9' }

// literal reads a number with its suffix.
func (*compiler) literal(text string) (*big.Int, *typ) {
	typed := plain(kindNumber)
	digits := strings.ReplaceAll(text, "_", "")

	for _, one := range numberTypes() {
		if cut, found := strings.CutSuffix(digits, one.name); found {
			digits = cut
			typed = intType(one.bits, one.signed)

			break
		}
	}

	n, ok := parseNumber(digits)
	need(ok)

	return n, typed
}

func parseNumber(digits string) (*big.Int, bool) {
	base := 10

	radixes := map[string]int{"0x": 16, "0o": 8, "0b": 2} //nolint:mnd // the prefix says the radix
	for prefix, radix := range radixes {
		if cut, found := strings.CutPrefix(digits, prefix); found {
			digits, base = cut, radix
		}
	}

	if digits == "" || len(digits) > wordBits || digits[0] == '-' || digits[0] == '+' {
		return nil, false
	}

	return new(big.Int).SetString(digits, base)
}

func byteLiteral(text string) (int64, bool) {
	body, found := strings.CutPrefix(text, "b'")
	body, closed := strings.CutSuffix(body, "'")

	if !found || !closed {
		return 0, false
	}

	if len(body) == 1 && body != "\\" && body[0] < 0x80 {
		return int64(body[0]), true
	}

	escapes := map[string]int64{
		`\n`: '\n', `\r`: '\r', `\t`: '\t', `\\`: '\\', `\0`: 0, `\'`: '\'', `\"`: '"',
	}
	out, ok := escapes[body]

	return out, ok
}

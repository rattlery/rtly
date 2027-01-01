package gaps

import (
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/ide"
)

const (
	maxBits     = 256
	maxExponent = 256
)

// claim is one proposition of a contract. Its env holds the parameters and then the result.
type claim func(env []value) bool

// said is a term of a contract. A number has no upper limit there.
type said struct {
	run func(env []value) value
	of  *typ
}

// contract reads the clauses of one function.
type contract struct {
	*cursor

	unit   *unit
	names  []string
	kinds  []*typ
	byRef  []bool
	result int
}

// lifted is the type a value has in a contract: unsigned numbers are naturals, signed integers.
func lifted(typed *typ) *typ {
	typed = typed.final()

	switch typed.kind {
	case kindInt:
		return intType(0, typed.signed)
	case kindTuple, kindOption, kindSlice:
		parts := make([]*typ, len(typed.elems))
		for index := range typed.elems {
			parts[index] = lifted(typed.elems[index])
		}

		return compound(typed.kind, parts...)
	case kindAny, kindNumber, kindBool, kindUnit, kindNever:
		return plain(typed.kind)
	default:
		return nil
	}
}

// open gives the type where one side says nothing of it.
func open(first, second *typ) (*typ, bool) {
	switch {
	case first.kind == kindAny:
		return second, true
	case second.kind == kindAny:
		return first, true
	case first.kind == kindNumber && second.integer():
		return second, !second.signed
	case second.kind == kindNumber && first.integer():
		return first, !first.signed
	default:
		return nil, false
	}
}

// both is the type of two terms that stand in one relation.
func both(first, second *typ) *typ {
	if found, ok := open(first, second); ok {
		return found
	}

	need(
		first.kind == second.kind && first.signed == second.signed &&
			len(first.elems) == len(second.elems),
	)

	if len(first.elems) == 0 {
		return first
	}

	parts := make([]*typ, len(first.elems))
	for index := range parts {
		parts[index] = both(first.elems[index], second.elems[index])
	}

	return compound(first.kind, parts...)
}

// holds reads a whole clause.
func (k *contract) holds(text string) claim {
	k.cursor = scan(text)
	out := k.prop()
	need(k.done())

	return out
}

func (k *contract) prop() claim {
	k.enter()
	defer k.leave()

	left := k.either()
	if !k.eat("→") {
		return left
	}

	right := k.prop()

	return func(env []value) bool { return !left(env) || right(env) }
}

func (k *contract) either() claim {
	all := []claim{}
	mixed := false

	for {
		one, paired := k.paired()
		all, mixed = append(all, one), mixed || paired

		if !k.eat("⊎") {
			break
		}

		need(len(all) < maxDepth)
	}

	if len(all) == 1 {
		return all[0]
	}

	// Which of the two binds more is not something to guess.
	need(!mixed)

	return func(env []value) bool {
		return slices.ContainsFunc(all, func(one claim) bool { return one(env) })
	}
}

func (k *contract) paired() (claim, bool) {
	all := []claim{k.negated()}

	for k.eat("×") {
		need(len(all) < maxDepth)
		all = append(all, k.negated())
	}

	if len(all) == 1 {
		return all[0], false
	}

	return func(env []value) bool {
		return !slices.ContainsFunc(all, func(one claim) bool { return !one(env) })
	}, true
}

func (k *contract) negated() claim {
	k.enter()
	defer k.leave()

	switch {
	case k.eat("¬"):
		need(k.peek() == "⊤" || k.peek() == "⊥" || k.peek() == "(" && k.propAhead())

		inside := k.negated()

		return func(env []value) bool { return !inside(env) }
	case k.eat("⊤"):
		return func([]value) bool { return true }
	case k.eat("⊥"):
		return func([]value) bool { return false }
	case k.peek() == "(" && k.propAhead():
		k.pos++

		inside := k.prop()
		k.want(")")

		return inside
	default:
		return k.relation()
	}
}

// propAhead says whether the bracket that comes next holds a proposition, not a term.
func (k *contract) propAhead() bool {
	depth := 0

	for index := k.pos; index < len(k.all); index++ {
		switch k.all[index].text {
		case "(":
			depth++
		case ")":
			depth--
		case "≡", "≠", "<", "≤", ">", "≥", "×", "⊎", "→", "¬", "⊤", "⊥":
			return true
		default:
		}

		if depth == 0 {
			break
		}
	}

	return false
}

func (k *contract) relation() claim {
	left := k.sum()
	symbol := k.next()
	right := k.sum()
	kind := both(left.of, right.of)
	first, second := left.run, right.run

	switch symbol {
	case "≡", "≠":
		wanted := symbol == "≡"

		return func(env []value) bool { return first(env).equal(second(env)) == wanted }
	case "<", "≤", ">", "≥":
		need(kind.integer())

		plainOp := map[string]string{"<": "<", "≤": "<=", ">": ">", "≥": ">="}[symbol]

		return func(env []value) bool { return ordered(plainOp, first(env).n.Cmp(second(env).n)) }
	default:
		giveUp()

		return nil
	}
}

func (k *contract) sum() said {
	k.enter()
	defer k.leave()

	out := k.product()

	for turns := 0; k.peek() == "+" || k.peek() == "-"; turns++ {
		need(turns < maxDepth)

		out = apply(k.next(), out, k.product())
	}

	return out
}

func (k *contract) product() said {
	out := k.power()

	for turns := 0; k.peek() == "*" || k.peek() == "/" || k.peek() == "%"; turns++ {
		need(turns < maxDepth)

		out = apply(k.next(), out, k.power())
	}

	return out
}

func (k *contract) power() said {
	k.enter()
	defer k.leave()

	out := k.applied()
	if !k.eat("^") {
		return out
	}

	base, exponent := out, k.power()
	need(base.of.integer() && exponent.of.integer() && !exponent.of.signed)

	first, second := base.run, exponent.run

	return said{of: base.of, run: func(env []value) value {
		amount, distance := first(env).n, second(env).n
		need(
			distance.Sign() >= 0 && distance.Cmp(big.NewInt(maxExponent)) <= 0 &&
				int64(amount.BitLen())*distance.Int64() <= maxExponent*4,
		)

		return bounded(new(big.Int).Exp(amount, distance, nil))
	}}
}

// bounded refuses a number too large to be worth a thought.
func bounded(n *big.Int) value {
	need(n.BitLen() <= maxBits)

	return number(n)
}

func apply(symbol string, left, right said) said {
	need(left.of.integer() && right.of.integer())

	kind := both(left.of, right.of)
	first, second := left.run, right.run

	return said{of: kind, run: func(env []value) value {
		low, high := first(env).n, second(env).n
		if symbol == "/" || symbol == "%" {
			need(low.Sign() >= 0 && high.Sign() > 0)
		}

		out, ok := arithmetic(symbol, low, high)
		need(ok && (kind.signed || out.Sign() >= 0))

		return bounded(out)
	}}
}

// library says that a word of the list library means what it says here.
func (k *contract) library(name string) {
	need(
		!slices.ContainsFunc(
			k.unit.file.Items,
			func(one ide.Item) bool { return one.Name == name },
		),
	)

	for _, one := range k.unit.file.Uses {
		need(strings.TrimSuffix(one.Name, "?") != name ||
			strings.HasPrefix(one.Path, "native") && strings.Contains(one.Path, "List"))
	}
}

func (k *contract) applied() said {
	k.enter()
	defer k.leave()

	if slices.Contains(k.names, k.peek()) {
		return k.atom()
	}

	switch k.peek() {
	case wordSome:
		k.pos++

		inside := k.atom()
		run := inside.run

		return said{
			of:  compound(kindOption, inside.of),
			run: func(env []value) value { return group(run(env)) },
		}
	case "length":
		k.pos++
		k.library("length")

		list := k.atom()
		need(list.of.kind == kindSlice)

		run := list.run

		return said{
			of:  intType(0, false),
			run: func(env []value) value { return whole(int64(len(run(env).items))) },
		}
	case "get_elem":
		k.pos++
		k.want("?")
		k.library("get_elem")

		list := k.atom()
		at := k.atom()
		need(list.of.kind == kindSlice && at.of.integer() && !at.of.signed)

		items, place := list.run, at.run

		return said{of: compound(kindOption, list.of.elems[0]), run: func(env []value) value {
			all, index := items(env).items, place(env).n
			if index.Cmp(big.NewInt(int64(len(all)))) >= 0 {
				return group()
			}

			return group(all[index.Int64()])
		}}
	default:
		return k.atom()
	}
}

func (k *contract) atom() said {
	k.enter()
	defer k.leave()

	found := k.take()

	switch text := found.text; {
	case text == "(":
		return k.bracketed()
	case isNumber(text):
		n, ok := parseNumber(text)
		need(ok)

		return said{of: plain(kindNumber), run: func([]value) value { return number(n) }}
	case slices.Contains(k.names, text):
		return k.named(slices.Index(k.names, text))
	case text == wordTrue || text == wordFalse:
		truthOf := text == wordTrue

		return said{of: plain(kindBool), run: func([]value) value { return truth(truthOf) }}
	case text == wordNone:
		return said{
			of:  compound(kindOption, plain(kindAny)),
			run: func([]value) value { return group() },
		}
	default:
		giveUp()

		return said{of: nil, run: nil}
	}
}

func (k *contract) bracketed() said {
	all := []said{k.sum()}

	for k.eat(",") {
		need(len(all) < maxWidth)
		all = append(all, k.sum())
	}

	k.want(")")

	if len(all) == 1 {
		return all[0]
	}

	kinds := make([]*typ, len(all))
	for index := range all {
		kinds[index] = all[index].of
	}

	return said{of: compound(kindTuple, kinds...), run: func(env []value) value {
		out := make([]value, len(all))
		for index := range all {
			out[index] = all[index].run(env)
		}

		return group(out...)
	}}
}

// named is a parameter or the result, with what is written behind it.
func (k *contract) named(spot int) said {
	kind := k.kinds[spot]

	// A reference is read through its state.
	if k.byRef[spot] {
		k.want(".")
		k.want("now")
	}

	run := func(env []value) value { return env[spot] }

	for turns := 0; k.peek() == "." && isNumber(k.ahead(1)); turns++ {
		need(turns < maxNest)

		k.pos++

		place, err := strconv.Atoi(k.next())
		need(
			err == nil && kind.kind == kindTuple && len(kind.elems) == 2 && place >= 0 && place < 2,
		)

		kind = kind.elems[place]
		from := run
		run = func(env []value) value { return from(env).items[place] }
	}

	return said{of: kind, run: run}
}

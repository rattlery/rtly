package gaps

import (
	"math/big"
	"strconv"
	"strings"
)

// value is a number, a truth value, or a tuple, option or slice of values.
type value struct {
	n     *big.Int
	items []value
	truth bool
}

func number(n *big.Int) value { return value{n: n, items: nil, truth: false} }

func whole(n int64) value { return number(big.NewInt(n)) }

func truth(b bool) value { return value{n: nil, items: nil, truth: b} }

// group is a tuple or a slice. An option is one of no item or one.
func group(items ...value) value { return value{n: nil, items: items, truth: false} }

func (v value) equal(other value) bool {
	if v.n != nil {
		return other.n != nil && v.n.Cmp(other.n) == 0
	}

	if v.truth != other.truth || len(v.items) != len(other.items) {
		return false
	}

	for index := range v.items {
		if !v.items[index].equal(other.items[index]) {
			return false
		}
	}

	return true
}

func (v value) show(typed *typ) string {
	typed = typed.final()

	switch typed.kind {
	case kindBool:
		return strconv.FormatBool(v.truth)
	case kindTuple:
		return "(" + v.shown(func(index int) *typ { return typed.elems[index] }) + ")"
	case kindSlice:
		return "[" + v.shown(func(int) *typ { return typed.elems[0] }) + "]"
	case kindOption:
		if len(v.items) == 0 {
			return wordNone
		}

		return wordSome + "(" + v.items[0].show(typed.elems[0]) + ")"
	case kindUnit:
		return "()"
	case kindAny, kindNumber, kindInt, kindNever:
		return v.n.String()
	default:
		return ""
	}
}

func (v value) shown(of func(int) *typ) string {
	parts := make([]string, len(v.items))
	for index := range v.items {
		parts[index] = v.items[index].show(of(index))
	}

	return strings.Join(parts, ", ")
}

// size orders inputs, the simplest first.
func (v value) size() int {
	out := 1
	if v.n != nil {
		out += v.n.BitLen()
	}

	for _, one := range v.items {
		out += one.size()
	}

	return out
}

package gaps

import (
	"math/big"
	"time"
)

const (
	maxTicks = 10000
	maxCalls = 64
	// clockEvery is how many turns pass between two looks at the clock.
	clockEvery = 64
)

// trapped is thrown where the code would panic, and overrun where it runs too long.
type (
	trapped struct{}
	overrun struct{}
)

type jumpKind uint8

const (
	jumpBreak jumpKind = iota
	jumpContinue
	jumpReturn
)

// jump leaves a loop or a function.
type jump struct {
	with value
	kind jumpKind
}

func trap() { panic(trapped{}) }

// machine bounds one run of a function and everything it calls.
type machine struct {
	until        time.Time
	ticks, calls int
}

func (m *machine) tick() {
	m.ticks++
	if m.ticks > maxTicks || m.ticks%clockEvery == 0 && time.Now().After(m.until) {
		panic(overrun{})
	}
}

type frame struct {
	machine *machine
	vars    []value
}

// eval is a compiled expression.
type eval func(*frame) value

type function struct {
	body    eval
	result  *typ
	params  []*typ
	names   []string
	mutable []bool
	written []string
	slots   int
}

func (f *function) call(limits *machine, args []value) value {
	limits.tick()
	limits.calls++

	if limits.calls > maxCalls {
		panic(overrun{})
	}

	inner := &frame{machine: limits, vars: make([]value, f.slots)}
	copy(inner.vars, args)

	out := f.run(inner)
	limits.calls--

	return out
}

func (f *function) run(inner *frame) (out value) { //nolint:nonamedreturns // a return sets it
	defer func() {
		switch got := recover().(type) {
		case nil:
		case jump:
			out = got.with
		default:
			panic(got)
		}
	}()

	return f.body(inner)
}

// loop runs one turn and says whether the loop goes on.
func loop(turn func()) (again bool) { //nolint:nonamedreturns // a break sets it
	defer func() {
		switch got := recover().(type) {
		case nil:
		case jump:
			if got.kind == jumpReturn {
				panic(got)
			}

			again = got.kind == jumpContinue
		default:
			panic(got)
		}
	}()

	turn()

	return true
}

// fit gives a number of the type, or traps where Rust's plain arithmetic would panic.
func fit(of *typ, n *big.Int) value {
	if !of.holds(n) {
		trap()
	}

	return number(n)
}

// wrap cuts a number to the bits of the type.
func wrap(of *typ, n *big.Int) value {
	bits, signed := of.bitsNow()
	modulus := new(big.Int).Lsh(big.NewInt(1), uint(bits))
	out := new(big.Int).Mod(n, modulus)

	if signed && out.Bit(bits-1) == 1 {
		out.Sub(out, modulus)
	}

	return number(out)
}

func clamp(of *typ, amount *big.Int) value {
	low, high := of.width()

	switch {
	case amount.Cmp(low) < 0:
		return number(low)
	case amount.Cmp(high) > 0:
		return number(high)
	default:
		return number(amount)
	}
}

// arithmetic is an operation on two numbers, before it is known to fit.
func arithmetic(op string, left, right *big.Int) (*big.Int, bool) {
	out := new(big.Int)

	switch op {
	case "+":
		return out.Add(left, right), true
	case "-":
		return out.Sub(left, right), true
	case "*":
		return out.Mul(left, right), true
	case "/":
		if right.Sign() == 0 {
			return nil, false
		}

		return out.Quo(left, right), true
	case "%":
		if right.Sign() == 0 {
			return nil, false
		}

		return out.Rem(left, right), true
	default:
		return nil, false
	}
}

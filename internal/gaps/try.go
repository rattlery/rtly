package gaps

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/ide"
)

// Trial is what the contract accepts for inputs that the user gave.
type Trial struct {
	Code string `json:"code,omitempty"`
	// Given is the inputs as they were read.
	Given   string   `json:"-"`
	Also    []string `json:"also"`
	Allowed bool     `json:"allowed"`
	Panics  bool     `json:"panics"`
}

var (
	// ErrNotRead says that the function or its contract is not one that is run here.
	ErrNotRead = errors.New("this function cannot be tried here")
	// ErrCount says that there is not one input for each parameter.
	ErrCount = errors.New("the function takes another number of inputs")
	// ErrInput says that an input is not a value of the parameter's type.
	ErrInput = errors.New("an input is not a value of its parameter's type")
)

// Try runs a function with the inputs, and lists other answers that the contract accepts.
func (s *Source) Try(ctx context.Context, item *ide.Item, inputs []string) (Trial, error) {
	out := Trial{Code: "", Given: "", Also: []string{}, Allowed: false, Panics: false}

	var read *subject

	if !Asked(item) || !careful(func() { read = s.subject(item) }) || ctx.Err() != nil {
		return out, ErrNotRead
	}

	if len(inputs) != len(read.called.params) {
		return out, ErrCount
	}

	values := make([]value, len(inputs))
	given := make([]string, len(inputs))

	for index, text := range inputs {
		param := read.called.params[index]

		if !careful(func() {
			values[index] = written(text, param)
			given[index] = short(values[index].show(param))
		}) {
			return out, ErrInput
		}
	}

	out.Given = strings.Join(given, ", ")

	if !careful(func() { out = read.try(values, out) }) {
		return out, ErrNotRead
	}

	return out, nil
}

func (s *subject) try(inputs []value, out Trial) Trial {
	if !s.allowed(inputs) {
		return out
	}

	out.Allowed = true
	given, panics, late := run(s.called, inputs, time.Now().Add(perFunction))
	need(!late)

	if panics {
		out.Panics = true

		return out
	}

	need(s.accepts(inputs, given))

	result := s.called.result
	need(result.final().kind != kindSlice && result.final().kind != kindUnit)

	out.Code = short(given.show(result))

	var near []*big.Int

	for _, one := range inputs {
		near = numbersIn(one, near)
	}

	for _, answer := range newPools(s.constants).answers(result, given, near) {
		if s.accepts(inputs, answer) && len(out.Also) < shownInputs*shownAnswer {
			out.Also = append(out.Also, short(answer.show(result)))
		}
	}

	return out
}

// written reads a value as a user writes it.
func written(text string, of *typ) value {
	need(len(text) <= maxText)

	c := scan(text)
	out := c.value(of)
	need(c.done())

	return out
}

func (c *cursor) value(typed *typ) value {
	c.enter()
	defer c.leave()

	typed = typed.final()

	switch typed.kind {
	case kindBool:
		said := c.next()
		need(said == wordTrue || said == wordFalse)

		return truth(said == wordTrue)
	case kindInt:
		return c.numberValue(typed)
	case kindOption:
		return c.optionValue(typed)
	case kindTuple:
		return c.tupleValue(typed)
	case kindSlice:
		return c.sliceValue(typed)
	case kindAny, kindNumber, kindUnit, kindNever:
		giveUp()

		return group()
	default:
		return group()
	}
}

func (c *cursor) numberValue(typed *typ) value {
	negative := c.eat("-")
	amount, ok := parseNumber(strings.ReplaceAll(c.next(), "_", ""))
	need(ok)

	if negative {
		amount.Neg(amount)
	}

	need(typed.holds(amount))

	return number(amount)
}

func (c *cursor) optionValue(typed *typ) value {
	if c.eat(wordNone) {
		return group()
	}

	c.want(wordSome)
	c.want("(")

	inside := c.value(typed.elems[0])
	c.want(")")

	return group(inside)
}

func (c *cursor) tupleValue(typed *typ) value {
	c.want("(")

	items := make([]value, len(typed.elems))

	for index := range items {
		items[index] = c.value(typed.elems[index])

		if index < len(items)-1 {
			c.want(",")
		}
	}

	c.want(")")

	return group(items...)
}

func (c *cursor) sliceValue(typed *typ) value {
	c.eat("&")
	c.want("[")

	var items []value

	for !c.eat("]") {
		need(len(items) < maxText)
		items = append(items, c.value(typed.elems[0]))

		if !c.eat(",") {
			c.want("]")

			break
		}
	}

	return group(items...)
}

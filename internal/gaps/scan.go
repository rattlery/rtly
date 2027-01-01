// Package gaps finds answers that a function's contract accepts and its code does not give.
package gaps

import (
	"slices"

	"github.com/rattlery/rtly/internal/ide"
)

const (
	maxDepth  = 48
	maxTokens = 4000
)

// unsupported is thrown for anything that is not read for certain.
type unsupported struct{}

func giveUp() { panic(unsupported{}) }

func need(ok bool) { //nolint:revive // an assertion is its flag
	if !ok {
		giveUp()
	}
}

type token struct {
	text       string
	start, end int
	literal    bool
}

// cursor walks the tokens of one text.
type cursor struct {
	all        []token
	pos, depth int
}

func joined(first, second string) bool {
	return slices.Contains([]string{
		"==", "!=", "<=", ">=", "&&", "||", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=",
		"<<", ">>", "<<=", ">>=", "..", wordThrough,
	}, first+second)
}

func scan(text string) *cursor {
	found := ide.Lexemes(text)
	need(len(found) <= maxTokens)

	all := make([]token, 0, len(found))

	for _, one := range found {
		made := token{
			text:    text[one.Start:one.End],
			start:   one.Start,
			end:     one.End,
			literal: one.Literal,
		}

		if last := len(all) - 1; last >= 0 && all[last].end == made.start && !made.literal &&
			!all[last].literal && joined(all[last].text, made.text) {
			all[last].text += made.text
			all[last].end = made.end

			continue
		}

		all = append(all, made)
	}

	return &cursor{all: all, pos: 0, depth: 0}
}

func (c *cursor) done() bool { return c.pos >= len(c.all) }

// ahead is the text of the token that stands n behind the next one, or "".
func (c *cursor) ahead(n int) string {
	if c.pos+n >= len(c.all) {
		return ""
	}

	return c.all[c.pos+n].text
}

func (c *cursor) peek() string { return c.ahead(0) }

func (c *cursor) take() token {
	need(!c.done())
	c.pos++

	return c.all[c.pos-1]
}

func (c *cursor) next() string { return c.take().text }

func (c *cursor) eat(text string) bool {
	if c.peek() != text {
		return false
	}

	c.pos++

	return true
}

func (c *cursor) want(text string) { need(c.eat(text)) }

// enter bounds how deep a text of a stranger nests.
func (c *cursor) enter() {
	c.depth++
	need(c.depth <= maxDepth)
}

func (c *cursor) leave() { c.depth-- }

// skip passes a bracketed part whole.
func (c *cursor) skip() {
	depth := 0

	for {
		switch c.next() {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		default:
		}

		if depth <= 0 {
			return
		}
	}
}

package starlark

import (
	"errors"
	"strings"
)

// ErrUnsure is a module() argument that may be there but cannot be read.
var ErrUnsure = errors.New("cannot tell what module() states")

// Literal is a string argument, with the place of the text between its quotes.
type Literal struct {
	Text       string
	Start, End int
}

type word struct {
	text  string
	start int
}

// ModuleArg reads a string argument of module(). The zero Literal means it is surely not there.
func ModuleArg(code, key string) (Literal, error) {
	words, err := words(code)
	if err != nil {
		return Literal{}, err
	}

	args, err := moduleArgs(words)
	if err != nil {
		return Literal{}, err
	}

	var out Literal

	found := false

	for _, arg := range args {
		if len(arg) < len("k=v") || arg[1].text != "=" {
			return Literal{}, ErrUnsure
		}

		if arg[0].text != key {
			continue
		}

		value := arg[2].text
		if found || len(arg) != len("k=v") || !plain(value) {
			return Literal{}, ErrUnsure
		}

		found = true
		out = Literal{
			Text:  value[1 : len(value)-1],
			Start: arg[2].start + 1,
			End:   arg[2].start + len(value) - 1,
		}
	}

	return out, nil
}

func plain(value string) bool {
	return len(value) > 1 && strings.ContainsRune(`"'`, rune(value[0])) &&
		!strings.HasPrefix(value, `"""`) && !strings.HasPrefix(value, "'''") &&
		!strings.Contains(value, `\`)
}

// CallSpan is where the arguments of module() start, or -1 where there is no call, and where
// the last one ends.
type CallSpan struct{ Open, Last int }

// ModuleCall finds the one module() call.
func ModuleCall(code string) (CallSpan, error) {
	none := CallSpan{Open: -1, Last: -1}

	words, err := words(code)
	if err != nil {
		return none, err
	}

	open, err := moduleCallAt(words)
	if err != nil || open < 0 {
		return none, err
	}

	last := words[open]

	for depth, pos := 0, open; ; pos++ {
		depth += nesting(words[pos].text)
		if depth == 0 {
			break
		}

		if words[pos].text != "," {
			last = words[pos]
		}
	}

	return CallSpan{Open: words[open].start + 1, Last: last.start + len(last.text)}, nil
}

// words leaves the comments out and fails on what has no end.
func words(code string) ([]word, error) {
	var (
		out  []word
		open []string
	)

	closes := map[string]string{")": "(", "]": "[", "}": "{"}

	for _, span := range Lexeme.FindAllStringIndex(code, -1) {
		text := code[span[0]:span[1]]

		switch text {
		case `"`, "'", "\x00":
			return nil, ErrUnsure
		case "(", "[", "{":
			open = append(open, text)
		case ")", "]", "}":
			if len(open) == 0 || open[len(open)-1] != closes[text] {
				return nil, ErrUnsure
			}

			open = open[:len(open)-1]
		default:
		}

		if text[0] != '#' {
			out = append(out, word{text: text, start: span[0]})
		}
	}

	if len(open) != 0 {
		return nil, ErrUnsure
	}

	return out, nil
}

// moduleArgs splits the one module() call.
func moduleArgs(words []word) ([][]word, error) {
	open, err := moduleCallAt(words)
	if err != nil || open < 0 {
		return nil, err
	}

	var out [][]word

	depth, from := 0, open+1

	for pos := from; ; pos++ {
		text := words[pos].text
		if depth == 0 && (text == "," || text == ")") {
			if pos > from {
				out = append(out, words[from:pos])
			}

			if text == ")" {
				return out, nil
			}

			from = pos + 1
		}

		depth += nesting(text)
	}
}

// Any other use of the name may be a second call, so it counts as unsure.
func moduleCallAt(words []word) (int, error) {
	open, depth := -1, 0

	for pos, this := range words {
		depth += nesting(this.text)

		next := textAt(words, pos+1)
		if this.text != "module" || next == "=" || textAt(words, pos-1) == "." {
			continue
		}

		if next != "(" || depth != 0 || open >= 0 {
			return 0, ErrUnsure
		}

		open = pos + 1
	}

	return open, nil
}

func textAt(words []word, pos int) string {
	if pos < 0 || pos >= len(words) {
		return ""
	}

	return words[pos].text
}

func nesting(text string) int {
	switch text {
	case "(", "[", "{":
		return 1
	case ")", "]", "}":
		return -1
	default:
		return 0
	}
}

package starlark

import "strings"

// Value is a plain literal: a string without escapes, a number, True or False.
type Value struct {
	Text   string
	String bool
}

// Call is a statement such as bazel_dep(name = "x").
type Call struct {
	Args map[string]Value
	Name string
	Line int
}

// Calls reads a file that is nothing but calls with plain named literals, and fails on any other.
// The number is the line of the first statement that is something else, or 0 where none can be told.
func Calls(code string) ([]Call, int, error) {
	if strings.Contains(strings.ReplaceAll(code, "\r\n", "\n"), "\r") {
		return nil, 0, ErrUnsure
	}

	words, err := words(code)
	if err != nil {
		return nil, 0, err
	}

	var out []Call

	for pos := 0; pos < len(words); {
		line := 1 + strings.Count(code[:words[pos].start], "\n")

		call, next, ok := oneCall(words, pos)
		if !ok {
			return nil, line, ErrUnsure
		}

		call.Line = line

		out = append(out, call)
		pos = next
	}

	return out, 0, nil
}

// oneCall reads the statement at pos and says where the next one starts.
func oneCall(words []word, pos int) (Call, int, bool) {
	call := Call{Name: textAt(words, pos), Args: map[string]Value{}, Line: 0}
	if !isName(call.Name) || textAt(words, pos+1) != "(" {
		return call, 0, false
	}

	for pos += 2; textAt(words, pos) != ")"; {
		if !argument(words, pos, call.Args) {
			return call, 0, false
		}

		pos += len("k=v")

		switch textAt(words, pos) {
		case ",":
			pos++
		case ")":
		default:
			return call, 0, false
		}
	}

	return call, pos + 1, true
}

// argument takes the "name = literal" at pos, which must be new to args.
func argument(words []word, pos int, args map[string]Value) bool {
	key := textAt(words, pos)
	value, ok := literal(textAt(words, pos+len("k=")))
	_, twice := args[key]

	if !isName(key) || textAt(words, pos+1) != "=" || !ok || twice {
		return false
	}

	args[key] = value

	return true
}

func isName(word string) bool {
	return word != "" && strings.Trim(word, "abcdefghijklmnopqrstuvwxyz_") == ""
}

func literal(word string) (Value, bool) {
	switch {
	case word == "True" || word == "False":
		return Value{Text: word, String: false}, true
	case word != "" && strings.Trim(word, "0123456789") == "":
		return Value{Text: word, String: false}, true
	case plain(word):
		return Value{Text: word[1 : len(word)-1], String: true}, true
	default:
		return Value{Text: "", String: false}, false
	}
}

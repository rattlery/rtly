package goals

import (
	"slices"
	"strings"
)

// Clause is the lines [first, last) of the declaration or equation around a line, counting from 0.
// It is empty on a blank line.
func Clause(text string, line int) (first, last int) { //nolint:nonamedreturns // two ints
	lines := strings.Split(text, "\n")
	if line < 0 || line >= len(lines) || strings.TrimSpace(lines[line]) == "" {
		return 0, 0
	}

	for first = line; first > 0 && !starts(lines[first]); {
		first--
	}

	for last = line + 1; last < len(lines) && !starts(lines[last]); {
		last++
	}

	return first, last
}

// starts says whether a line begins a clause, being neither blank nor indented.
func starts(line string) bool {
	return strings.TrimSpace(line) != "" && line[0] != ' ' && line[0] != '\t'
}

const (
	between = " \t\r\n(){};\""
	// Before a name there may be modifiers, as in "abbrev pub name : type".
	maxModifiers = 2
)

// NameAt is the name around a byte offset of AnTT text, or empty.
func NameAt(text string, offset int) string {
	if offset < 0 || offset > len(text) {
		return ""
	}

	first := strings.LastIndexAny(text[:offset], between) + 1

	last := strings.IndexAny(text[offset:], between)
	if last < 0 {
		return text[first:]
	}

	return text[first : offset+last]
}

// Defines says whether AnTT text declares a name.
func Defines(text, name string) bool {
	if name == "" || name == ":" || strings.HasPrefix(name, "-") {
		return false
	}

	return slices.ContainsFunc(strings.Split(text, "\n"), func(line string) bool {
		if !starts(line) {
			return false
		}

		words := strings.Fields(line)
		at := slices.Index(words, name)

		return at >= 0 && at <= maxModifiers && at+1 < len(words) &&
			strings.ContainsAny(words[at+1][:1], ":({")
	})
}

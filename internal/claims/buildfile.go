package claims

import (
	"slices"
	"strings"
)

type tokenKind int

const (
	markToken tokenKind = iota
	wordToken
	textToken
)

type token struct {
	text string
	kind tokenKind
}

func (t token) is(kind tokenKind, text string) bool { return t.kind == kind && t.text == text }

func declaredNames(source string) []string {
	tokens := tokensOf(source)
	rules := []string{libraryRule}

	for idx := range tokens {
		if renamesRule(tokens[idx:]) {
			rules = append(rules, tokens[idx].text)
		}
	}

	var out []string

	for idx, one := range tokens {
		if one.kind == wordToken && slices.Contains(rules, one.text) &&
			at(tokens, idx+1).is(markToken, "(") && !at(tokens, idx-1).is(markToken, ".") {
			out = append(out, nameArgument(tokens[idx+1:]))
		}
	}

	return out
}

func renamesRule(from []token) bool {
	const value, after = 2, 3

	return at(from, 0).kind == wordToken && at(from, 1).is(markToken, "=") &&
		at(from, value).text == libraryRule && !at(from, after).is(markToken, "(")
}

func at(tokens []token, idx int) token {
	if idx < 0 || idx >= len(tokens) {
		return token{text: "", kind: markToken}
	}

	return tokens[idx]
}

func nameArgument(call []token) string {
	depth := 0

	for idx, one := range call {
		depth += one.nesting()

		if depth == 0 {
			return ""
		}

		if depth == 1 && one.is(wordToken, "name") && at(call, idx+1).is(markToken, "=") {
			return plainText(call[idx+1:])
		}
	}

	return ""
}

func (t token) nesting() int {
	if t.kind != markToken {
		return 0
	}

	switch t.text {
	case "(", "[", "{":
		return 1
	case ")", "]", "}":
		return -1
	default:
		return 0
	}
}

func plainText(from []token) string {
	const after = 2

	value, end := at(from, 1), at(from, after)
	if value.kind == textToken && (end.is(markToken, ",") || end.is(markToken, ")")) {
		return value.text
	}

	return ""
}

func tokensOf(source string) []token {
	var out []token

	for source != "" {
		var one token

		switch first := source[0]; {
		case first == '#':
			_, source, _ = strings.Cut(source, "\n")

			continue
		case strings.IndexByte(" \t\r\n\\", first) >= 0:
			source = source[1:]

			continue
		case first == '"' || first == '\'':
			quote := quoteOf(source)
			size := stringSize(source, quote)
			literal := unquoted(source[:size], quote)
			one, source = token{text: literal, kind: textToken}, source[size:]
		case inWord(first):
			end := 1
			for end < len(source) && inWord(source[end]) {
				end++
			}

			one, source = token{text: source[:end], kind: wordToken}, source[end:]
		default:
			one, source = token{text: source[:1], kind: markToken}, source[1:]
		}

		out = append(out, one)
	}

	return out
}

func inWord(char byte) bool {
	return char == '_' || '0' <= char && char <= '9' ||
		'a' <= char && char <= 'z' || 'A' <= char && char <= 'Z'
}

func quoteOf(source string) string {
	quote := source[:1]

	if triple := quote + quote + quote; strings.HasPrefix(source, triple) {
		return triple
	}

	return quote
}

func stringSize(source, quote string) int {
	for idx := len(quote); idx < len(source); idx++ {
		if source[idx] == '\\' {
			idx++

			continue
		}

		if strings.HasPrefix(source[idx:], quote) {
			return idx + len(quote)
		}
	}

	return len(source)
}

func unquoted(literal, quote string) string {
	if strings.Contains(literal, "\\") {
		return ""
	}

	return strings.TrimSuffix(strings.TrimPrefix(literal, quote), quote)
}

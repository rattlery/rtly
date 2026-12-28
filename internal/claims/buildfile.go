package claims

import (
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/starlark"
)

type tokenKind int

const (
	markToken tokenKind = iota
	wordToken
	textToken
)

type token struct {
	text    string
	kind    tokenKind
	at, end int
}

func (t token) is(kind tokenKind, text string) bool { return t.kind == kind && t.text == text }

func declaredNames(source string) []string {
	calls := libraryCalls(source)
	out := make([]string, 0, len(calls))

	for _, call := range calls {
		out = append(out, nameArgument(call))
	}

	return out
}

// libraryCalls is each call of the library rule, from its opening mark to the end of the file.
func libraryCalls(source string) [][]token {
	tokens := tokensOf(source)
	rules := []string{libraryRule}

	for idx := range tokens {
		if renamesRule(tokens[idx:]) {
			rules = append(rules, tokens[idx].text)
		}
	}

	var out [][]token

	for idx, one := range tokens {
		if one.kind == wordToken && slices.Contains(rules, one.text) &&
			at(tokens, idx+1).is(markToken, "(") && !at(tokens, idx-1).is(markToken, ".") {
			out = append(out, tokens[idx+1:])
		}
	}

	return out
}

// reposIn names the repos that the strings of the call point into.
func reposIn(call []token) []string {
	var out []string

	depth := 0

	for _, one := range call {
		depth += one.nesting()
		if depth == 0 {
			break
		}

		if label, external := strings.CutPrefix(one.text, "@"); external && one.kind == textToken {
			repo, _, _ := strings.Cut(label, "//")
			out = append(out, repo)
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
		return token{text: "", kind: markToken, at: 0, end: 0}
	}

	return tokens[idx]
}

func nameArgument(call []token) string { return argument(call, "name") }

func argument(call []token, key string) string {
	if from := stated(call, key); from != nil {
		return plainText(from)
	}

	return ""
}

func states(call []token, key string) bool { return stated(call, key) != nil }

// stated gives the tokens from the = of the argument key on, or nil.
func stated(call []token, key string) []token {
	depth := 0

	for idx, one := range call {
		depth += one.nesting()

		if depth == 0 {
			return nil
		}

		if depth == 1 && one.is(wordToken, key) && at(call, idx+1).is(markToken, "=") {
			return call[idx+1:]
		}
	}

	return nil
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

	for _, span := range starlark.Lexeme.FindAllStringIndex(source, -1) {
		text := source[span[0]:span[1]]

		if text == `"` || text == "'" {
			break
		}

		if text[0] == '#' || text == `\` {
			continue
		}

		one := classified(text)
		one.at, one.end = span[0], span[1]
		out = append(out, one)
	}

	return out
}

var wordStart = regexp.MustCompile(`^\w`)

func classified(text string) token {
	switch first := text[0]; {
	case first == '"' || first == '\'':
		return token{text: unquoted(text, quoteOf(text)), kind: textToken, at: 0, end: 0}
	case wordStart.MatchString(text):
		return token{text: text, kind: wordToken, at: 0, end: 0}
	default:
		return token{text: text, kind: markToken, at: 0, end: 0}
	}
}

func quoteOf(source string) string {
	quote := source[:1]

	if triple := quote + quote + quote; strings.HasPrefix(source, triple) {
		return triple
	}

	return quote
}

func unquoted(literal, quote string) string {
	if strings.Contains(literal, "\\") {
		return ""
	}

	return strings.TrimSuffix(strings.TrimPrefix(literal, quote), quote)
}

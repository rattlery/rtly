package calls

import (
	"slices"
	"strings"
)

// declaration is the function as written: its attributes, signature and proof clauses.
func (f *function) declaration() string {
	text := &parser{source: f.source, crate: nil, dir: ""}
	until := f.signed
	first := text.firstOf(f.start)
	from := text.tokens[first].at

	stop := len(text.text)
	if until < len(text.tokens) {
		stop = text.tokens[until].at
	}

	if until > 0 && text.at(until-1) == ";" {
		stop = text.tokens[until-1].at
	}

	indent := text.text[strings.LastIndexByte(text.text[:from], '\n')+1 : from]
	lines := strings.Split(strings.TrimRight(text.text[from:stop], " \t\r\n"), "\n")

	for idx := range lines {
		if strings.TrimSpace(indent) == "" {
			lines[idx] = strings.TrimPrefix(lines[idx], indent)
		}

		lines[idx] = strings.TrimRight(lines[idx], "\r")
	}

	return strings.Join(lines, "\n")
}

// firstOf is the first token of a function's declaration: its attributes and modifiers.
func (p *parser) firstOf(pos int) int {
	for pos > 0 {
		before := p.at(pos - 1)

		switch {
		case slices.Contains([]string{wordPub, wordConst, wordUnsafe, wordAsync, wordExtern, "default"}, before):
			pos--
		case p.tokens[pos-1].kind == literal && p.at(p.before(pos-1)) == wordExtern:
			pos--
		case before == ")" && p.at(p.opener(pos-1)-1) == wordPub:
			pos = p.opener(pos-1) - 1
		case before == "]" && p.at(p.opener(pos-1)-1) == "#":
			pos = p.opener(pos-1) - 1
		default:
			return pos
		}
	}

	return pos
}

// before is the place of the token ahead of the one at pos.
func (*parser) before(pos int) int { return pos - 1 }

// opener is the bracket that the one at pos closes, or 0.
func (p *parser) opener(pos int) int {
	for spot := pos - 1; spot > 0; spot-- {
		if p.ends[spot] == pos+1 {
			return spot
		}
	}

	return 0
}

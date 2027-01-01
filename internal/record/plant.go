package record

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/ide"
)

// Mutant is one small mistake planted in the body of a function.
type Mutant struct {
	// Was and Now are the sign or word at Line, and what stands there instead.
	Was, Now string
	// Text is the whole file with the mistake in it.
	Text string
	Line int
}

// Verdict is what a check of one mutant showed.
type Verdict string

// The verdicts. Only the first says that a contract, or another proof duty, noticed the mistake.
const (
	Caught   Verdict = "the check found it"
	Invalid  Verdict = "it did not compile"
	Survived Verdict = "nothing found it"
	Unknown  Verdict = "the check did not finish"
)

// Judge reads the verdict on a mutant from the report of its check.
func Judge(report *goals.Report) Verdict {
	switch {
	case len(report.Goals) > 0:
		return Caught
	case len(report.Errors) > 0:
		return Invalid
	case report.Complete:
		return Survived
	default:
		return Unknown
	}
}

// Functions are the names of the functions of a file that mistakes can be planted in: those that
// state a contract.
func Functions(name, text string) []string {
	var out []string

	read := ide.Read(name, text)

	for index := range read.Items {
		item := &read.Items[index]
		if item.Kind == ide.Func && !item.Test && !item.Ghost && len(item.Clauses) > 0 {
			out = append(out, item.Path)
		}
	}

	return out
}

// Mutants are the mistakes to plant in one function, each alone. Contracts, comments, strings,
// proofs and assertions are left as they are.
func Mutants(name, text, function string) []Mutant {
	body, found := bodyOf(name, text, function)
	if !found {
		return nil
	}

	planter := &planter{text: text, out: nil}
	tokens := scan(text, false)

	for index := 0; index < len(tokens); index++ {
		one := tokens[index]
		if one.start < body.Start || one.end > body.End || one.proof {
			continue
		}

		index = planter.read(tokens, index)
	}

	return planter.out
}

func bodyOf(name, text, function string) (ide.Span, bool) {
	items := ide.Read(name, text).Items
	found := slices.IndexFunc(items, func(item ide.Item) bool {
		return item.Kind == ide.Func && item.Path == function
	})

	if found < 0 {
		return ide.Span{Start: 0, End: 0}, false
	}

	return items[found].Body, true
}

type planter struct {
	text string
	out  []Mutant
}

func (p *planter) add(start, end int, now string) {
	p.out = append(p.out, Mutant{
		Was: p.text[start:end], Now: now, Line: lineAt(p.text, start),
		Text: p.text[:start] + now + p.text[end:],
	})
}

// read plants what can be planted at the token and gives the last token it took.
func (p *planter) read(tokens []token, index int) int {
	one := tokens[index]

	switch {
	case one.class == word && strings.HasPrefix(p.text[one.start:one.end], "assert"):
		return pastArguments(p.text, tokens, index)
	case one.class == word:
		p.word(one)
	case one.class == punct:
		return p.sign(tokens, index)
	default:
	}

	return index
}

// word turns true and false around and raises a whole number by one.
func (p *planter) word(one token) {
	said := p.text[one.start:one.end]

	switch said {
	case "true":
		p.add(one.start, one.end, "false")
	case "false":
		p.add(one.start, one.end, "true")
	default:
		digits := len(said) - len(strings.TrimLeftFunc(said, unicode.IsDigit))
		// A number after a dot is the field of a tuple.
		if digits == 0 || strings.HasSuffix(p.text[:one.start], ".") || !numberEnd(said[digits:]) {
			return
		}

		number, err := strconv.ParseUint(said[:digits], 10, 63)
		if err == nil {
			p.add(one.start, one.start+digits, strconv.FormatUint(number+1, 10))
		}
	}
}

// numberEnd says that rest is nothing or the type of a number.
func numberEnd(rest string) bool {
	if rest == "" {
		return true
	}

	size, typed := strings.CutPrefix(rest, "u")
	if !typed {
		size, typed = strings.CutPrefix(rest, "i")
	}

	return typed && slices.Contains([]string{"8", "16", "32", "64", "128", "size"}, size)
}

func swapped(sign string) string {
	pairs := []string{"<", "<=", ">", ">=", "+", "-", "==", "!=", "&&", "||"}

	at := slices.Index(pairs, sign)
	if at < 0 {
		return ""
	}

	return pairs[at^1]
}

// sign reads the signs that stand together from index on, and gives the last of them. Only a
// sign with space around it is an operator here, so that generics and arrows stay.
func (p *planter) sign(tokens []token, index int) int {
	last := index
	for last+1 < len(tokens) && tokens[last+1].class == punct &&
		tokens[last+1].start == tokens[last].end {
		last++
	}

	start, end := tokens[index].start, tokens[last].end
	before, _ := utf8.DecodeLastRuneInString(p.text[:start])
	after, _ := utf8.DecodeRuneInString(p.text[end:])

	if now := swapped(p.text[start:end]); now != "" &&
		unicode.IsSpace(before) && unicode.IsSpace(after) {
		p.add(start, end, now)
	}

	return last
}

// pastArguments is the index of the token that closes the bracket of an assertion at index.
func pastArguments(text string, tokens []token, index int) int {
	depth := 0

	for next := index + 1; next < len(tokens); next++ {
		said := text[tokens[next].start:tokens[next].end]

		switch said {
		case "(":
			depth++
		case ")":
			depth--
			if depth == 0 {
				return next
			}
		default:
			if depth == 0 && said != "!" {
				return index
			}
		}
	}

	return len(tokens)
}

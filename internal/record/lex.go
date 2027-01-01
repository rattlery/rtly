package record

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

type class uint8

const (
	word class = iota
	punct
	quoted
	comment
)

type token struct {
	start, end int
	class      class
	// proof is set between ⟦ and ⟧ and in AnTT, where names end at other signs.
	proof bool
}

const (
	proofOpen  = "⟦"
	proofClose = "⟧"
	anttEnds   = " \t\r\n\f(){}⦃⦄.;,@\""
)

// scan splits Rattle or AnTT source. It reads no grammar: only words, signs, strings and comments.
func scan(text string, antt bool) []token {
	var out []token

	depth := 0

	for pos := 0; pos < len(text); {
		first, size := utf8.DecodeRuneInString(text[pos:])
		if unicode.IsSpace(first) {
			pos += size

			continue
		}

		proof := antt || depth > 0
		one := next(text[pos:], proof)
		one.start, one.end, one.proof = pos, pos+one.end, proof
		out = append(out, one)

		switch text[pos:one.end] {
		case proofOpen:
			depth++
		case proofClose:
			depth = max(0, depth-1)
		default:
		}

		pos = one.end
	}

	return out
}

// next is the token that text starts with, its end counted from there.
func next(text string, proof bool) token {
	size, kind := commentSize(text, proof), comment
	if size == 0 {
		size, kind = quotedSize(text, proof), quoted
	}

	if size == 0 {
		size, kind = signSize(text, proof)
	}

	return token{start: 0, end: size, class: kind, proof: false}
}

// commentSize is the size of the comment text starts with, or 0.
func commentSize(text string, proof bool) int {
	switch {
	case proof && strings.HasPrefix(text, "--"), !proof && strings.HasPrefix(text, "//"):
		return upTo(text, "\n", false)
	case proof && strings.HasPrefix(text, "{-"):
		return upTo(text, "-}", true)
	case !proof && strings.HasPrefix(text, "/*"):
		return nested(text)
	default:
		return 0
	}
}

// quotedSize is the size of the string or character text starts with, or 0.
func quotedSize(text string, proof bool) int {
	switch {
	case text[0] == '"':
		return closing(text, '"')
	case proof:
		return 0
	case text[0] == '\'':
		return charOrLifetime(text)
	default:
		return rawString(text)
	}
}

func signSize(text string, proof bool) (int, class) {
	first, size := utf8.DecodeRuneInString(text)

	switch {
	case first == '(' || strings.HasPrefix(text, proofOpen) || strings.HasPrefix(text, proofClose):
		return size, punct
	case proof && !strings.ContainsRune(anttEnds, first):
		return anttName(text), word
	case inWord(first):
		return len(text) - len(strings.TrimLeftFunc(text, inWord)), word
	default:
		return size, punct
	}
}

func inWord(char rune) bool {
	return char == '_' || unicode.IsLetter(char) || unicode.IsDigit(char)
}

func anttName(text string) int {
	end := strings.IndexFunc(text, func(char rune) bool {
		return unicode.IsSpace(char) || strings.ContainsRune(anttEnds+proofOpen+proofClose, char)
	})
	if end < 0 {
		return len(text)
	}

	return end
}

func upTo(text, mark string, with bool) int {
	end := strings.Index(text, mark)

	switch {
	case end < 0:
		return len(text)
	case with:
		return end + len(mark)
	default:
		return end
	}
}

// nested is the size of a block comment, which holds others.
func nested(text string) int {
	depth := 0

	for pos := 0; pos+1 < len(text); pos++ {
		switch text[pos : pos+2] {
		case "/*":
			depth++
			pos++
		case "*/":
			depth--
			pos++
		default:
		}

		if depth == 0 {
			return pos + 1
		}
	}

	return len(text)
}

func closing(text string, quote byte) int {
	for pos := 1; pos < len(text); pos++ {
		switch text[pos] {
		case '\\':
			pos++
		case quote:
			return pos + 1
		default:
		}
	}

	return len(text)
}

// charOrLifetime tells 'a' from the lifetime in &'a u8, of which only the quote is taken.
func charOrLifetime(text string) int {
	if len(text) > 1 && text[1] != '\\' {
		_, size := utf8.DecodeRuneInString(text[1:])
		if len(text) <= 1+size || text[1+size] != '\'' {
			return 1
		}
	}

	return closing(text, '\'')
}

// rawString is the size of r"…" or br#"…"#, or 0.
func rawString(text string) int {
	rest := strings.TrimPrefix(text, "b")
	if !strings.HasPrefix(rest, "r") {
		return 0
	}

	marks := len(rest[1:]) - len(strings.TrimLeft(rest[1:], "#"))
	if !strings.HasPrefix(rest[1+marks:], `"`) {
		return 0
	}

	head := len(text) - len(rest) + marks + len(`r"`)

	return head + upTo(text[head:], `"`+strings.Repeat("#", marks), true)
}

// canon is the text without what a formatter changes: comments, spacing and trailing commas.
func canon(text string, antt bool) string {
	var out strings.Builder

	tokens := scan(text, antt)
	named := false

	for index, one := range tokens {
		if one.class == comment {
			continue
		}

		said := text[one.start:one.end]
		if said == "," && closes(text, tokens[index+1:]) {
			continue
		}

		name := one.class != punct
		if name && named {
			_ = out.WriteByte(' ')
		}

		_, _ = out.WriteString(said)
		named = name
	}

	return out.String()
}

func closes(text string, rest []token) bool {
	for _, one := range rest {
		if one.class != comment {
			return strings.ContainsAny(text[one.start:one.start+1], ")]}")
		}
	}

	return false
}

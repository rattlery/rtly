package ide

import "strings"

// Uncommented is a clause's text with each comment, of Rattle or of AnTT, made a space, so that
// its lines can be joined without one comment taking the rest.
func Uncommented(text string) string {
	var out strings.Builder

	kept := 0

	for pos := 0; pos < len(text); {
		made := clauseLexeme(text[pos:])
		if made.class == comment {
			out.WriteString(text[kept:pos])
			out.WriteByte(' ')
			kept = pos + made.end
		}

		pos += max(made.end, 1)
	}

	out.WriteString(text[kept:])

	return out.String()
}

func clauseLexeme(text string) lexeme {
	switch {
	case strings.HasPrefix(text, "--"):
		return anttLineComment(text)
	case strings.HasPrefix(text, "{-"):
		return anttBlockComment(text)
	case strings.IndexByte(" \t\r\n\f", text[0]) >= 0:
		return lexeme{start: 0, end: 1, class: sign, open: false}
	default:
		return next(text)
	}
}

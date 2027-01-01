package ide

// Lexeme is one word, literal or sign of a text. Comments are none.
type Lexeme struct {
	Start, End int
	Literal    bool
}

// Lexemes reads a text into its words, literals and signs.
func Lexemes(text string) []Lexeme {
	all := lex(text)
	out := make([]Lexeme, 0, len(all))

	for _, one := range all {
		if one.class != comment {
			out = append(out, Lexeme{Start: one.start, End: one.end, Literal: one.class == literal})
		}
	}

	return out
}

package ide

import (
	"path"
	"strings"
)

// Uncommented is a Rattle clause's text with each comment made a space, so that its lines can be
// joined without one comment taking the rest.
func Uncommented(text string) string {
	return blanked(text, next)
}

func uncommentedIn(name, text string) string {
	if path.Ext(name) == anttExtension {
		return blanked(text, anttNext)
	}

	return Uncommented(text)
}

func blanked(text string, read func(string) lexeme) string {
	out, kept := make([]byte, 0, len(text)), 0

	for pos := 0; pos < len(text); {
		if strings.IndexByte(" \t\r\n\f", text[pos]) >= 0 {
			pos++

			continue
		}

		made := read(text[pos:])
		if made.class == comment {
			out = append(append(out, text[kept:pos]...), ' ')
			kept = pos + made.end
		}

		pos += max(made.end, 1)
	}

	return string(append(out, text[kept:]...))
}

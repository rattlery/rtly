package claims

import "regexp"

var cutName = regexp.MustCompile(`\.{3}#[0-9a-f]{16}"`)

// CutNote is the line to say when core cut a long claim name, or "".
func CutNote(raw []byte) string {
	if !cutName.Match(raw) {
		return ""
	}

	return "A claim name was too long, so it was cut and ends in a hash of the whole name."
}

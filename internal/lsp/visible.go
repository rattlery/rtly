package lsp

import (
	"bytes"
	"regexp"
	"unicode"
)

// jsonControl finds the escapes of control characters in encoded JSON, and skips an escaped
// backslash.
var jsonControl = regexp.MustCompile(`\\\\|\\[bf]|\\u00[01][0-9a-f]`)

// visible takes control and format characters, such as those that reorder text, out of every
// string of an encoded message. Tabs and line breaks stay.
func visible(body []byte) []byte {
	body = jsonControl.ReplaceAllFunc(body, func(found []byte) []byte {
		if string(found) == `\\` {
			return found
		}

		return nil
	})

	return bytes.Map(func(char rune) rune {
		if unicode.In(char, unicode.Cc, unicode.Cf) {
			return -1
		}

		return char
	}, body)
}

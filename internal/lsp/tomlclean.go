package lsp

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

// clean is text from outside without any control, format or zero-width character. Line breaks and
// tabs stay. It goes first, before anything measures or marks up the text.
func clean(text string) string {
	return say.Clean(strings.Map(func(char rune) rune {
		switch {
		case char == '\n' || char == '\t':
			return char
		case unicode.In(char, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp,
			unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector):
			return -1
		default:
			return char
		}
	}, text))
}

// plain is one line of text from a hub, a file or an author, without what hides or reorders it.
func plain(text string) string {
	spaced := strings.Map(func(char rune) rune {
		if unicode.IsSpace(char) {
			return ' '
		}

		return char
	}, text)

	return strings.Join(strings.Fields(clean(spaced)), " ")
}

// markdown shows the text as it is, so that it makes no link, image or markup.
func markdown(text string) string {
	marks := strings.NewReplacer(
		`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`,
		"<", `\<`, ">", `\>`, "!", `\!`, "#", `\#`, "|", `\|`, "~", `\~`,
		"&", `\&`, "@", `\@`, "://", `\://`,
	)

	return host.ReplaceAllString(marks.Replace(plain(text)), `${1}\.`)
}

// host finds what an editor links without "://" before it.
var host = regexp.MustCompile(`(?i)(www)\.`)

// validName reports a full package name, the only kind that is asked for or linked.
func validName(name string) bool {
	spec, err := fetch.ParseSpec(name)

	return err == nil && spec.Version == "" && lock.Moved(name) == spec.Full()
}

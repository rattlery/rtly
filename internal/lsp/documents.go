package lsp

import (
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/lock"
)

// Encoding is how the character of a position is counted.
type Encoding string

// The encodings the server offers. UTF-16 is the protocol's default.
const (
	UTF8  Encoding = "utf-8"
	UTF16 Encoding = "utf-16"
)

// Position is a zero-based line and character.
type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

// Document is a file the editor has open, with its unsaved text.
type Document struct {
	URI     string
	Path    string
	Text    string
	Version int
}

func (e Encoding) width(char rune) int {
	if e == UTF8 {
		return utf8.RuneLen(char)
	}

	return utf16.RuneLen(char)
}

// Offset is the byte of the text at a position, kept inside the line and on a whole character.
func (d *Document) Offset(position Position, encoding Encoding) int {
	start := 0

	for range position.Line {
		end := strings.IndexAny(d.Text[start:], "\r\n")
		if end < 0 {
			return len(d.Text)
		}

		if strings.HasPrefix(d.Text[start+end:], "\r\n") {
			end++
		}

		start += end + 1
	}

	units := 0

	for index, char := range d.Text[start:] {
		units += encoding.width(char)
		if char == '\r' || char == '\n' || units > position.Character {
			return start + index
		}
	}

	return len(d.Text)
}

// Position is where a byte of the text is.
func (d *Document) Position(offset int, encoding Encoding) Position {
	var position Position

	offset = min(max(offset, 0), len(d.Text))

	for index, char := range d.Text {
		if index+utf8.RuneLen(char) > offset {
			break
		}

		switch {
		case char == '\n', char == '\r' && !strings.HasPrefix(d.Text[index+1:], "\n"):
			position.Line++
			position.Character = 0
		case char != '\r':
			position.Character += encoding.width(char)
		default:
		}
	}

	return position
}

// PathOf is the file a URI names. Only file URIs name one.
func PathOf(uri string) (string, bool) {
	parsed, err := url.Parse(plainShare(uri))
	if err != nil || parsed.Scheme != "file" || parsed.Path == "" {
		return "", false
	}

	path := parsed.Path

	switch {
	case parsed.Host != "" && parsed.Host != "localhost":
		path = "//" + parsed.Host + path
	case len(path) > 2 && path[2] == ':':
		path = path[1:]
	default:
	}

	return filepath.FromSlash(path), true
}

// url.Parse takes no %24 in a host, and editors write \\wsl$ that way.
func plainShare(uri string) string {
	head, rest, found := strings.Cut(uri, "%24/")
	if found && strings.EqualFold(head, "file://wsl") {
		return head + "$/" + rest
	}

	return uri
}

// fileURI is the URI of a path, the reverse of PathOf.
func fileURI(path string) string {
	path = filepath.ToSlash(path)
	host := ""

	if rest, shared := strings.CutPrefix(path, "//"); shared {
		host, path, _ = strings.Cut(rest, "/")
	}

	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	out := new(url.URL)
	out.Scheme, out.Host, out.Path = "file", host, path

	return out.String()
}

// served reports whether the server answers for a file. Editors send it others, such as any TOML.
const (
	buildName  = "BUILD.bazel"
	moduleName = "MODULE.bazel"
)

func served(path string) bool {
	name := filepath.Base(path)

	return name == config.FileName || name == lock.FileName ||
		filepath.Ext(name) == RattleExtension || filepath.Ext(name) == anttExtension ||
		name == buildName || name == moduleName
}

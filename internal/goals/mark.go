package goals

import (
	"strings"
	"unicode/utf8"

	"github.com/rattlery/rtly/internal/ide"
)

// MarkAt marks a line and column of f, both from 1, inside the item around them.
func MarkAt(code *ide.File, line, column int) Mark {
	offset := 0

	for range line - 1 {
		next := strings.IndexByte(code.Text[offset:], '\n')
		if next < 0 {
			break
		}

		offset += next + 1
	}

	rest, _, _ := strings.Cut(code.Text[offset:], "\n")
	indent := len(rest) - len(strings.TrimLeft(rest, " \t"))

	item := code.Enclosing(offset + indent)
	if item == nil {
		return Mark{Path: "", Hash: [32]byte{}, Offset: 0}
	}

	for range column - 1 {
		_, size := utf8.DecodeRuneInString(rest)
		rest, offset = rest[size:], offset+size
	}

	// The name stays put when comments above the item change.
	return Mark{Path: item.Path, Hash: item.Hash, Offset: offset - item.At.Start}
}

// Find gives the line of the mark in f from 1, and whether the item is unchanged. The line is 0
// where the item is gone.
func (m Mark) Find(code *ide.File) (int, bool) {
	item := m.item(code)
	if item == nil {
		return 0, false
	}

	offset := min(max(item.At.Start+m.Offset, 0), len(code.Text))

	return 1 + strings.Count(code.Text[:offset], "\n"), item.Hash == m.Hash
}

// item prefers the unchanged one where several share a path.
func (m Mark) item(code *ide.File) *ide.Item {
	var found *ide.Item

	for index := range code.Items {
		item := &code.Items[index]

		switch {
		case m.Path == "" || item.Path != m.Path:
		case item.Hash == m.Hash:
			return item
		case found == nil:
			found = item
		default:
		}
	}

	return found
}

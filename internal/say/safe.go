package say

import (
	"bytes"
	"io"
	"strings"
	"unicode"
)

type safe struct{ out io.Writer }

// Safe keeps text from the hub or a project file from commanding a terminal or a CI log.
func Safe(out io.Writer) io.Writer { return safe{out: out} }

// Unwrap gives the writer below, for machine output that must keep every byte.
func (s safe) Unwrap() io.Writer { return s.out }

func (s safe) Write(data []byte) (int, error) {
	_, err := io.WriteString(s.out, Clean(string(data)))

	return len(data), err
}

// JSON writes "##[" in encoded JSON so that no CI runner reads it, and the value stays the same.
func JSON(data []byte) []byte {
	return bytes.ReplaceAll(data, []byte(oldCommand), []byte(`##\u005b`))
}

// Raw takes every wrapper off out.
func Raw(out io.Writer) io.Writer {
	for {
		wrapped, ok := out.(interface{ Unwrap() io.Writer })
		if !ok {
			return out
		}

		out = wrapped.Unwrap()
	}
}

// The older form of a CI workflow command, which a runner obeys anywhere in a line.
const oldCommand = "##["

// Clean drops control characters and what opens a CI workflow command.
func Clean(text string) string {
	text = strings.Map(func(char rune) rune {
		if unicode.IsControl(char) && char != '\n' && char != '\t' {
			return -1
		}

		return char
	}, text)

	for strings.Contains(text, oldCommand) {
		text = strings.ReplaceAll(text, oldCommand, "")
	}

	lines := strings.Split(text, "\n")
	for i, line := range lines {
		for rest := strings.TrimSpace(line); strings.HasPrefix(rest, "::"); rest = strings.TrimSpace(line) {
			line = strings.Replace(line, "::", "", 1)
		}

		lines[i] = line
	}

	return strings.Join(lines, "\n")
}

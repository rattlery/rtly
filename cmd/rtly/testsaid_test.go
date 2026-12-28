package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestUnclearCutsNoRune(t *testing.T) {
	t.Parallel()

	said := unclear(ran{code: 0, out: "é" + strings.Repeat("a", stderrTail-1)}, nil)
	if !utf8.ValidString(said) {
		t.Fatalf("%q", said[:4])
	}
}

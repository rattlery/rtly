package main

import (
	"io"
	"slices"
	"strings"
	"testing"
)

func TestEveryCommandReadsNamesAlike(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "rtly.lock", "[[package]]\nname = \"github.com/acme/hex\"\n"+
		"version = \"1.0.0\"\nsha256 = \""+strings.Repeat("a", 64)+"\"\ndirect = true\n")

	for typed, want := range map[string]string{
		"remove hex":                  "remove github.com/acme/hex",
		"why hex@1.0.0":               "why github.com/acme/hex",
		"why hex@9.0.0":               "why github.com/acme/hex@9.0.0",
		"info hex@1.0.0":              "info github.com/acme/hex@1.0.0",
		"add acme/hex@^1 other":       "add github.com/acme/hex@^1 other",
		"diff hex@1.0.0 hex@2.0.0":    "diff github.com/acme/hex 1.0.0 2.0.0",
		"diff hex@1.0.0 2.0.0 --json": "diff github.com/acme/hex 1.0.0 2.0.0 --json",
		"deprecate hex why/not":       "deprecate github.com/acme/hex why/not",
		"search acme/hex":             "search acme/hex",

		"add https://rattlery.dev/packages/github.com/acme/hex": "add github.com/acme/hex",
		"info rattlery.dev/packages/github.com/acme/hex/":       "info github.com/acme/hex",
	} {
		if got := strings.Join(readNames(strings.Fields(typed), io.Discard), " "); got != want {
			t.Errorf("%q reads as %q, want %q", typed, got, want)
		}
	}

	var said strings.Builder

	got := readNames([]string{cmdAdd, "acme/a", "acme/b"}, &said)
	if !slices.Equal(got, []string{cmdAdd, "github.com/acme/a", "github.com/acme/b"}) ||
		strings.Count(said.String(), "needs the full name") != 1 {
		t.Errorf("got %v and said %q", got, said.String())
	}
}

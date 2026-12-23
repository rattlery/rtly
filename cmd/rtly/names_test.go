package main

import (
	"strings"
	"testing"
)

func TestEveryCommandReadsNamesAlike(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "rtly.lock", "[[package]]\nname = \"github.com/acme/hex\"\n"+
		"version = \"1.0.0\"\nsha256 = \""+strings.Repeat("a", 64)+"\"\ndirect = true\n")

	for typed, want := range map[string]string{
		"remove hex":     "remove github.com/acme/hex",
		"why hex@1.0.0":  "why github.com/acme/hex",
		"why hex@9.0.0":  "why github.com/acme/hex@9.0.0",
		"info hex@1.0.0": "info github.com/acme/hex@1.0.0",
		"add https://github.com/acme/hex.git@^1 other": "add github.com/acme/hex@^1 other",
		"diff hex@1.0.0 hex@2.0.0":                     "diff github.com/acme/hex 1.0.0 2.0.0",
		"diff hex@1.0.0 2.0.0 --json":                  "diff github.com/acme/hex 1.0.0 2.0.0 --json",
		"deprecate hex why/not":                        "deprecate github.com/acme/hex why/not",
		"search acme/hex":                              "search acme/hex",

		"add https://rattlery.dev/packages/github.com/acme/hex": "add github.com/acme/hex",
		"info rattlery.dev/packages/github.com/acme/hex/":       "info github.com/acme/hex",
	} {
		args, err := readNames(strings.Fields(typed))
		if got := strings.Join(args, " "); got != want || err != nil {
			t.Errorf("%q reads as %q, want %q: %v", typed, got, want, err)
		}
	}
}

func TestANameWithoutAHostIsUnknownOnEveryCommand(t *testing.T) {
	t.Chdir(t.TempDir())

	for typed, want := range map[string]string{
		"add github.com/a/b acme/hex@^1": "github.com/acme/hex@^1",
		"remove acme/hex":                "github.com/acme/hex",
		"update acme/hex":                "github.com/acme/hex",
		"why acme/hex":                   "github.com/acme/hex",
		"info Acme/Hex":                  "github.com/acme/hex",
		"diff acme/hex 1.0.0 2.0.0":      "github.com/acme/hex",
		"install acme/hex":               "github.com/acme/hex",
		"uninstall acme/hex":             "github.com/acme/hex",
		"recheck acme/hex":               "github.com/acme/hex",
		"yank acme/hex@1.0.0":            "github.com/acme/hex@1.0.0",
		"unyank acme/hex@1.0.0":          "github.com/acme/hex@1.0.0",
		"undeprecate acme/hex":           "github.com/acme/hex",
		"deprecate github.com/a/b old --successor acme/hex": "github.com/acme/hex",
		"key require acme/hex":                              "github.com/acme/hex",
		"key add acme":                                      "github.com/acme",
		"key off acme":                                      "github.com/acme",
		"key remove acme 0123":                              "github.com/acme",
		"new acme/hex":                                      "github.com/acme/hex",
		"new acme/libs/hex":                                 "gitlab.com/acme/libs/hex",
		"init --name acme/hex":                              "github.com/acme/hex",
		"init --name acme/my_x.rt":                          "github.com/acme/my_x.rt",
	} {
		code, out, errText := runCLI(t, strings.Fields(typed)...)
		if code != exitUsage || out != "" ||
			!strings.HasPrefix(errText, "rtly: unknown name ") ||
			!strings.HasSuffix(errText, "type it in full, "+want+"\n") {
			t.Errorf("%q: %d %q %q", typed, code, out, errText)
		}
	}
}

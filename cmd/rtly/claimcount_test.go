package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

func TestConfirmShowsTheClaimCountBeforeTheQuestion(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	for name, body := range map[string]string{
		"BUILD":      "rattle_library(name = \"app\", srcs = [\"src/lib.rt\"])\n",
		"src/lib.rt": "x",
	} {
		full := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(full), 0o750)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(full, []byte(body), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	var out strings.Builder

	err := confirm(strings.NewReader("n\n"), &out, new(pack.Result), claimCount(dir))
	if err == nil {
		t.Error("a no went through")
	}

	shown := out.String()
	count := strings.Index(shown, "Claims: ")

	if count < 0 || strings.Index(shown, "[y/N]") < count {
		t.Errorf("%q", shown)
	}
}

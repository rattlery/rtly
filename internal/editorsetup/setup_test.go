package editorsetup_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/editorsetup"
)

func machine(t *testing.T) *editorsetup.Machine {
	t.Helper()

	dir := t.TempDir()

	return &editorsetup.Machine{
		Getenv: func(string) string { return "" },
		Dir:    dir, Config: filepath.Join(dir, "config"), GOOS: runtime.GOOS,
	}
}

func apply(t *testing.T, name string, target *editorsetup.Machine) []editorsetup.File {
	t.Helper()

	setup, err := editorsetup.Prepare(name, target)
	if err != nil {
		t.Fatal(name, err)
	}

	for index := range setup.Files {
		err = editorsetup.Write(&setup.Files[index])
		if err != nil {
			t.Fatal(name, err)
		}
	}

	return setup.Files
}

func TestSetupTwiceAndBrokenFiles(t *testing.T) {
	t.Parallel()

	for _, name := range editorsetup.Names() {
		target := machine(t)

		first := apply(t, name, target)
		if len(first) == 0 || len(apply(t, name, target)) != 0 {
			t.Error(name, "was not set up once and then left as it is", len(first))

			continue
		}

		path := first[0].Path

		err := os.WriteFile(path, []byte("{ rtly broken"), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		_, err = editorsetup.Prepare(name, target)
		if !errors.Is(err, editorsetup.ErrLeftAlone) || !strings.Contains(err.Error(), "by hand") {
			t.Error(name, err)
		}
	}
}

func TestAppendKeepsLineEnds(t *testing.T) {
	t.Parallel()

	target := machine(t)
	path := apply(t, "kakoune", target)[0].Path

	err := os.WriteFile(path, []byte("set global tabstop 4\r\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	got := string(apply(t, "kakoune", target)[0].Data)
	if strings.Count(got, "\r\n") != strings.Count(got, "\n") ||
		len(apply(t, "kakoune", target)) != 0 {
		t.Error(got)
	}
}

func TestSetupKeepsOtherSettings(t *testing.T) {
	t.Parallel()

	for name, old := range map[string]string{
		"zed":   "{\n  // mine\n  \"theme\": \"One\",\n}\n",
		"helix": "[[language]]\nname = \"go\"\n",
		"emacs": "(setq inhibit-startup-screen t)\n",
	} {
		target := machine(t)
		first := apply(t, name, target)

		err := os.WriteFile(first[0].Path, []byte(old), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		apply(t, name, target)

		got, err := os.ReadFile(first[0].Path)
		if err != nil {
			t.Fatal(err)
		}

		kept := strings.TrimRight(old, "}\n,")
		if !strings.Contains(string(got), kept) || !strings.Contains(string(got), "rtly") ||
			len(apply(t, name, target)) != 0 {
			t.Error(name, string(got))
		}
	}
}

package lsp

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/rattlery/rtly/internal/goals"
)

// formatters puts this test binary on PATH under the names, as a stand-in for a formatter.
func formatters(t *testing.T, names ...string) {
	t.Helper()

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()

	for _, name := range names {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}

		from, err := os.Open(self) //nolint:gosec // this test binary
		if err != nil {
			t.Fatal(err)
		}

		//nolint:gosec // a program in a folder of the test
		into, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY, 0o700)
		if err != nil {
			t.Fatal(err)
		}

		_, err = io.Copy(into, from)
		if closed := into.Close(); err == nil {
			err = closed
		}

		from.Close() //nolint:errcheck,gosec,revive // only read

		if err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("PATH", dir)
	t.Setenv("RATTLE_HOME", "")
	t.Setenv("LSP_TEST_FAKE_RTLY", "format")
}

func formats(t *testing.T, dir, text, want string) {
	t.Helper()

	run, found := findFormatter(dir)
	if !found {
		t.Fatal("no formatter")
	}

	once, err := run(t.Context(), text)
	if err != nil || once != want {
		t.Fatalf("%q %v", once, err)
	}

	twice, err := run(t.Context(), once)
	if err != nil || twice != once {
		t.Errorf("%q %v", twice, err)
	}
}

//nolint:paralleltest // it sets PATH
func TestRTFormatUsesACopyAndKeepsLineEnds(t *testing.T) {
	formatters(t, "rattle_format")
	formats(t, t.TempDir(), "a  b\r\nc\r\n", "a b\r\nc\r\n")
	formats(t, t.TempDir(), "a  b\n", "a b\n")
}

//nolint:paralleltest // it sets PATH
func TestRTFormatAsksCargoInACargoRattleProject(t *testing.T) {
	formatters(t, "cargo", "cargo-rattle")

	root := t.TempDir()

	if _, found := findFormatter(root); found {
		t.Error("a formatter outside a cargo rattle project")
	}

	err := os.WriteFile(filepath.Join(root, goals.FoundationMarker), nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	formats(t, root, "a  b\r\n", "a b\r\n")
}

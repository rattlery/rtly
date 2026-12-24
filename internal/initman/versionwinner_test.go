package initman_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestInitSaysWhichVersionWon(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, "MODULE.bazel"),
		[]byte("module(name = \"lib\", version = \"1.0\")\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	notes := func(version string) []string {
		opts := &initman.Options{ //nolint:exhaustruct_v5 // the rest is inferred
			Name: "github.com/acme/lib", Version: version,
		}
		_ = initman.Infer(context.Background(), dir, opts) //nolint:errcheck // notes only

		return opts.Notes
	}

	want := "--version 1.2.0 won over MODULE.bazel's 1.0.0, which a plain rtly init puts back: " +
		"set the version in MODULE.bazel too"
	if got := notes("1.2.0"); !slices.Contains(got, want) {
		t.Errorf("flag: %q", got)
	}

	err = os.WriteFile(filepath.Join(dir, "rattlery.json"), []byte(`{"version":"1.2.0"}`), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	want = "MODULE.bazel won over rattlery.json: the version goes from 1.2.0 to 1.0.0"
	if got := notes(""); !slices.Contains(got, want) {
		t.Errorf("plain: %q", got)
	}
}

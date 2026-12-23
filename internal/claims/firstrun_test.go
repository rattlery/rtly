package claims_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestToolchainNoteNamesWhatIsMissing(t *testing.T) {
	t.Parallel()

	none := func(string) (string, error) { return "", fs.ErrNotExist }
	note := claims.ToolchainNote(none)

	for _, want := range []string{"gcc and bazel", "apt install gcc", "bazel-9.3.1-linux-x86_64"} {
		if !strings.Contains(note, want) {
			t.Errorf("no %q in %q", want, note)
		}
	}

	found := func(name string) (string, error) { return name, nil }

	if got := claims.ToolchainNote(found); got != "" {
		t.Errorf("%q", got)
	}
}

func TestNeedsOverrideOnlyForARattleDependencyWithoutOne(t *testing.T) {
	t.Parallel()

	const dep = "bazel_dep(name = \"rattle\", version = \"0.1\")\n"

	for text, want := range map[string]bool{
		dep: true,
		dep + "local_path_override(module_name = \"rattle\", path = \"t\")\n": false,
		"module(name = \"x\")\n": false,
	} {
		dir := t.TempDir()

		err := os.WriteFile(filepath.Join(dir, "MODULE.bazel"), []byte(text), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		if got := claims.NeedsOverride(dir); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
}

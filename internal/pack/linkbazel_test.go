package pack_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

func TestSourcesSkipsOnlyBazelsOwnLinks(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, "MODULE.bazel"), nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = os.Symlink(t.TempDir(), filepath.Join(dir, "bazel-"+filepath.Base(dir)))
	if err != nil {
		t.Skip(err)
	}

	_, err = pack.Sources(dir)
	if err != nil {
		t.Errorf("err = %v", err)
	}

	err = os.Symlink(t.TempDir(), filepath.Join(dir, "bazel-rules-local"))
	if err != nil {
		t.Fatal(err)
	}

	_, err = pack.Sources(dir)
	if err == nil {
		t.Error("a link of the user's own was skipped")
	}
}

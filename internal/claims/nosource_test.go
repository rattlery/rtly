package claims_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/claims"
)

const toolHash = "sha256:309f3cbb242242718db444b03c3710fa317ea62b654fb490e943de31e34d021d"

func TestFromSourceWithoutRattleSource(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	err := os.MkdirAll(filepath.Join(dir, "bin"), 0o750)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(dir, "bin", "tool"), []byte("x"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	out, err := claims.FromSource(dir, toolHash, "", "")
	if err != nil {
		t.Fatal(err)
	}

	var got core.Claims

	err = json.Unmarshal(out, &got)
	if err != nil {
		t.Fatal(err)
	}

	if got.Rattlec != "rattle sha256:309f3cbb24224271" || got.CompilerHash != toolHash ||
		got.Properties == nil || len(got.Properties) != 0 {
		t.Fatalf("got %s", out)
	}
}

func TestFromSourceKeepsRattleSourceOnTheOldPath(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, "lib.rattle"), []byte("x"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = claims.FromSource(dir, toolHash, "", "")
	if err == nil {
		t.Fatal("a tree with Rattle source and no BUILD must still be refused")
	}
}

func TestEmptyRefusesABadHash(t *testing.T) {
	t.Parallel()

	_, err := claims.Empty("sha256:abc")
	if err == nil {
		t.Fatal("want an error")
	}
}

package claims_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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

	out, err := claims.FromSource(dir, toolHash)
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

func TestHasSourceFindsRattleAndProofFiles(t *testing.T) {
	t.Parallel()

	for _, name := range []string{srcLib, "proofs/Lib.antt"} {
		dir := tree(t, map[string]string{name: "x"})
		if !claims.HasSource(dir) {
			t.Errorf("%s is not seen as source", name)
		}

		_, err := claims.FromSource(dir, toolHash)
		if err != nil || claims.Unclaimed(dir) == "" {
			t.Errorf("%s with no BUILD file must be accepted with a warning: %v", name, err)
		}
	}
}

func TestEmptyRefusesABadHash(t *testing.T) {
	t.Parallel()

	_, err := claims.Empty("sha256:abc")
	if err == nil {
		t.Fatal("want an error")
	}
}

func TestAProjectWithoutBazelRunsNoAnttAndClaimsNothing(t *testing.T) {
	bin := tree(t, map[string]string{anttName: "not a program", anttName + ".exe": "not a program"})
	for _, name := range []string{anttName, anttName + ".exe"} {
		err := os.Chmod(filepath.Join(bin, name), 0o700) //nolint:gosec // a fake program
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())

	got, err := claims.Gather(t.Context(), tree(t, map[string]string{"proofs/Lib.antt": "x"}))
	if err != nil || len(got.Warnings) != 0 ||
		!strings.Contains(string(got.Claims), `"properties":[]`) {
		t.Fatalf("%v %q %s", err, got.Warnings, got.Claims)
	}
}

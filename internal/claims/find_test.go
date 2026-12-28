package claims_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func tree(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()

	for name, body := range files {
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

	return dir
}

const (
	ver1        = "1.0.0"
	rattleBuilt = "src/rattle/build/rattle"
)

func lib1(name string) string { return "rattle_library(\n    name = \"" + name + "\",\n)\n" }

func TestFromSourceReadsASubfolderLibrary(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{"pkg/BUILD.bazel": lib1("pkg")})

	hash := "sha256:309f3cbb242242718db444b03c3710fa317ea62b654fb490e943de31e34d021d"

	out, err := claims.FromSource(dir, hash)
	if err != nil || len(out) == 0 {
		t.Errorf("out = %s, %v", out, err)
	}
}

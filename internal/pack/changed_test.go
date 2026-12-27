package pack_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

func TestChangedNamesWhatDiffersFromTheArchive(t *testing.T) {
	t.Parallel()

	dir := repo(t, map[string]string{
		gitIgnore:         "out/\n",
		pack.ManifestFile: manifestJSON,
		rootBuild:         rootLib,
		srcA:              "a",
		srcB:              "b",
	})

	packed, err := pack.Pack(dir)
	if err != nil {
		t.Fatal(err)
	}

	put := func(name, body string) {
		full := filepath.Join(dir, filepath.FromSlash(name))

		made := os.MkdirAll(filepath.Dir(full), 0o750)
		if made != nil {
			t.Fatal(made)
		}

		made = os.WriteFile(full, []byte(body), 0o600)
		if made != nil {
			t.Fatal(made)
		}
	}

	put("out/made", "m")
	put(bazelLock, "{}")

	if got := packed.Changed(dir); len(got) != 0 {
		t.Errorf("unchanged: %v", got)
	}

	put(pack.ManifestFile, strings.Replace(manifestJSON, "1.4.0", "1.4.1", 1))
	put(srcA, "A")
	put("src/new.rt", "n")

	err = os.Remove(filepath.Join(dir, "src", "b.rt"))
	if err != nil {
		t.Fatal(err)
	}

	want := []string{pack.ManifestFile, srcA, srcB, "src/new.rt"}
	if got := packed.Changed(dir); !slices.Equal(got, want) {
		t.Errorf("changed: %v", got)
	}
}

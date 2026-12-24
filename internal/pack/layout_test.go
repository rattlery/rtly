package pack_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/pack"
)

const hashed = "sha256:0000000000000000000000000000000000000000000000000000000000000000"

// layouts writes into dir a manifest an editor has spaced out and reordered, and gives its bytes.
func layouts(t *testing.T, dir string) []byte {
	t.Helper()

	man := manifest.Manifest{
		Name: "github.com/acme/app", Version: "1.0.0", Description: "Spaced out",
		License: "MIT", Keywords: nil, Toolchain: hashed, CacheKey: "", Deps: []manifest.Dep{},
		Files: []manifest.File{{Role: "source", Hash: hashed, Size: 1}},
	}

	key, code := manifest.CacheKey(man)
	if code != "" {
		t.Fatal(code)
	}

	man.CacheKey = key

	flat, err := manifest.Encode(man)
	if err != nil {
		t.Fatal(err)
	}

	var loose map[string]any

	err = json.Unmarshal(flat, &loose)
	if err != nil {
		t.Fatal(err)
	}

	spaced, err := json.MarshalIndent(loose, "", "    ")
	if err != nil {
		t.Fatal(err)
	}

	moved := strings.Replace(string(spaced), "{\n", "{\r\n    \"format\": 1,\r\n", 1)
	moved = strings.Replace(moved, "    \"format\": 1,\n", "", 1)

	write(t, dir, moved)

	return flat
}

func write(t *testing.T, dir, text string) {
	t.Helper()

	err := os.WriteFile(filepath.Join(dir, pack.ManifestFile), []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}
}

func TestParseReadsAnyLayout(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	flat := layouts(t, dir)

	raw, err := pack.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}

	got, code := pack.Parse(raw)
	want, bad := manifest.Parse(flat)

	if code != "" || bad != "" || got.CacheKey != want.CacheKey {
		t.Fatalf("%q %q %+v", code, bad, got)
	}

	packed, err := pack.Pack(dir)
	if err != nil || packed.Name != want.Name {
		t.Fatal(err)
	}
}

func TestStateDepsWritesOneLine(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	flat := layouts(t, dir)
	tree := t.TempDir()

	err := pack.StateDeps(dir, tree)
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(tree, pack.ManifestFile)) //nolint:gosec // the test's
	if err != nil || !bytes.Equal(got, flat) {
		t.Fatal(string(got), err)
	}
}

func TestPackNamesTheLineOfABadKey(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]string{
		"{\n \"format\": 1,\n \"nom\": \"x\"\n}":                     "unknown field(s): nom (line 3)",
		"{\n \"format\": 1,\n \"name\": \"a\",\n \"name\": \"b\"\n}": "second name (line 4)",
		"{\n \"format\": 1,\n}":                                      "comma before the closing } (line 2)",
		"{\n \"format\": null\n}":                                    "null is not allowed, give a value",
		"{\n \"format\": 1.0\n}":                                     "write 1.0 as a whole number (line 2)",
		"{\n \"format\" 1\n}":                                        "it is not valid JSON",
	} {
		dir := t.TempDir()
		write(t, dir, text)

		_, err := pack.Pack(dir)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", text, err)
		}
	}
}

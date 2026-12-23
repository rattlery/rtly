package initman_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/initman"
)

func TestWriteListsDirectDeps(t *testing.T) {
	t.Parallel()

	dir := project(t)
	installed := filepath.Join(dir, ".rtly", "pkgs", "github.com", "rattlery", "json", "0.3.1")

	err := os.MkdirAll(installed, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	put(t, installed, "rattlery.json", "{}")
	put(t, dir, "rtly.lock", "[[package]]\nname = \"rattlery/json\"\nversion = \"0.3.1\"\n"+
		"sha256 = \"ab\"\nindex = 1\ndirect = true\n\n[[package]]\nname = \"rattlery/utf\"\n"+
		"version = \"1.0.0\"\nsha256 = \"cd\"\nindex = 2\n")

	want := manifest.Dep{
		Name: "github.com/rattlery/json", Version: "0.3.1", Manifest: manifest.Hash([]byte("{}")),
	}

	first, err := initman.Write(t.Context(), dir, options())
	if err != nil {
		t.Fatal(err)
	}

	man, code := manifest.Parse(first)
	if code != "" || len(man.Deps) != 1 || man.Deps[0] != want {
		t.Fatalf("deps %+v %v", man.Deps, code)
	}

	err = os.RemoveAll(filepath.Join(dir, ".rtly"))
	if err != nil {
		t.Fatal(err)
	}

	second, err := initman.Write(t.Context(), dir, options())
	if err != nil || !bytes.Equal(second, first) {
		t.Fatalf("second init changed: %s %v", second, err)
	}
}

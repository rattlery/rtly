package lsp_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/lsp"
)

const crateUser = "fn f() {\n    other::encode();\n}\n"

// crateProject locks one package and opens a file that calls it by the crate name "other".
func crateProject(t *testing.T, trusted bool, build func(dir, name string)) *typing {
	t.Helper()

	dir := t.TempDir()
	locked := ".rtly/pkgs/github.com/rattlery/hex/" + libVersion

	writeTree(t, dir, map[string]string{
		manifestFile:           "[package]\nname = \"github.com/rattlery/shapes\"\n",
		libName:                crateUser,
		"src/local.rt":         "pub fn encode_local() {}\n",
		locked + "/src/lib.rt": "pub fn encode() {}\n",
		lock.FileName: string(lock.File{Packages: []lock.Package{{
			Name: "github.com/rattlery/hex", Version: libVersion, SHA256: strings.Repeat("0", 64),
			Publisher: "", Signed: "", Module: "", Index: 0, Direct: true,
		}}}.Encode()),
	})
	build(dir, filepath.Join(dir, filepath.FromSlash(locked), "BUILD.bazel"))

	made := &typing{
		editor: start(t, (*lsp.Server).ServeFeatures),
		texts:  map[string]string{}, versions: map[string]int{}, dir: dir,
	}
	made.initialize(map[string]any{
		rootKey: uriOf(dir), "initializationOptions": map[string]any{"trusted": trusted},
	})

	for range 200 {
		if strings.Contains(
			fmt.Sprint(made.items(libName, crateUser+"fn g() {\n    enco▮")),
			"encode_local",
		) {
			return made
		}

		time.Sleep(20 * time.Millisecond)
	}

	t.Fatal("the project was not read")

	return nil
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()

	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(path), 0o700)
		if err == nil {
			err = os.WriteFile(path, []byte(text), 0o600)
		}

		if err != nil {
			t.Fatal(err)
		}
	}
}

func library(t *testing.T, path, name string) {
	t.Helper()

	err := os.WriteFile(path, []byte("rattle_library(name = \""+name+"\")\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
}

func TestOnlyATrustedFolderNamesALockedCrate(t *testing.T) {
	t.Parallel()

	for _, trusted := range []bool{false, true} {
		editor := crateProject(t, trusted, func(_, name string) { library(t, name, "other") })
		at := editor.at(libName, strings.Replace(crateUser, "encode", "enc▮ode", 1))

		found, ok := editor.result("textDocument/definition", at).([]any)

		named := ok && len(found) == 1 && strings.Contains(fmt.Sprint(found[0]), "/hex/")
		if named != trusted {
			t.Errorf("trusted %v: %v", trusted, found)
		}
	}
}

func TestAnUntrustedFolderReadsNoBuildFileOutsideIt(t *testing.T) {
	t.Parallel()

	outside := filepath.Join(t.TempDir(), "BUILD.bazel")
	library(t, outside, "leaked")

	editor := crateProject(t, false, func(_, name string) {
		module := filepath.Join(filepath.Dir(name), "MODULE.bazel")

		err := os.WriteFile(module, []byte("module(name = \"hex\")\n"), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		err = os.Symlink(outside, name)
		if err != nil {
			t.Skip("no symbolic links here:", err)
		}
	})

	typed := crateUser + "fn g() {\n    enco▮"
	for _, item := range editor.items(libName, typed) {
		if said := fmt.Sprint(item); strings.Contains(said, "leaked") {
			t.Error(said)
		}
	}
}

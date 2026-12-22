package claims_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/claims"
)

const hashOfNothing = "sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

func standardPackage(t *testing.T, name string) string {
	t.Helper()

	dir := t.TempDir()
	files := map[string]string{
		"rattlery.json": `{"cache_key":"` + hashOfNothing + `","deps":[],"description":"x",` +
			`"files":[{"hash":"` + hashOfNothing + `","role":"source","size":0}],"format":1,` +
			`"license":"Apache-2.0","name":"` + name + `","toolchain":"` + hashOfNothing + `","version":"0.1.0"}`,
		"bin/rattle":              compiler,
		"src/rattle/MODULE.bazel": "module(name = \"rattle\")\n",
	}

	for _, library := range core.StandardLibraries() {
		files["src/rattle/library/"+library+"/BUILD.bazel"] = "load(\"//bazel:rules.bzl\", " +
			"\"rattle_library\")\n\nrattle_library(\n    name = \"" + library + "\",\n)\n"
		files["src/rattle/library/"+library+"/src/lib.rattle"] = ""
	}

	for path, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(path))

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

func TestToolchainPackageBuildsItsOwnTree(t *testing.T) {
	t.Parallel()

	dir := standardPackage(t, core.ToolchainPackage)
	tree := filepath.Join(dir, "src", "rattle")

	var built []string

	run := func(_ context.Context, root string, args ...string) error {
		if root != tree {
			t.Errorf("built in %s", root)
		}

		_, err := os.Stat(filepath.Join(tree, "build", "rattle"))
		if err != nil {
			t.Errorf("no compiler for the build: %v", err)
		}

		built = args

		return nil
	}

	got, err := claims.GatherBazel(t.Context(), dir, run)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Contains(built, "//library/os:os") ||
		!slices.Contains(built, "--@rules_rust//rust/toolchain/channel=nightly") ||
		len(got.Libraries) != len(core.StandardLibraries()) {
		t.Fatalf("built %v, reported %v", built, got.Libraries)
	}

	_, err = os.Stat(filepath.Join(tree, "build"))
	if !os.IsNotExist(err) {
		t.Fatalf("the compiler's copy was left behind: %v", err)
	}
}

func TestOtherPackageWithTheSameFoldersIsOrdinary(t *testing.T) {
	t.Parallel()

	dir := standardPackage(t, "someone/rattle-toolchain")

	run := func(_ context.Context, root string, _ ...string) error {
		if strings.HasSuffix(filepath.ToSlash(root), core.ToolchainTree) {
			_, err := os.Stat(filepath.Join(root, "build", "rattle"))
			if err == nil {
				t.Error("treated as the toolchain")
			}
		}

		return nil
	}

	got, err := claims.GatherBazel(t.Context(), dir, run)
	if err == nil && len(got.Libraries) == len(core.StandardLibraries()) {
		t.Fatalf("claimed as the standard library: %v", got.Libraries)
	}

	t.Log(err)
}

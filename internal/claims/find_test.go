package claims_test

import (
	"errors"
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

func lib1(name string) string { return "rattle_library(\n    name = \"" + name + "\",\n)\n" }

func TestPackageFindsTheLibraryInASubfolder(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{
		"BUILD.bazel":      "rattle_binary(\n    name = \"app\",\n)\n",
		"core/BUILD.bazel": lib1("core"),
		"cli/BUILD":        "rattle_binary(\n    name = \"cli\",\n)\n",
	})

	got, plan, err := claims.Package(dir, "owner/thing")
	if err != nil || filepath.Base(got) != "core" || plan.Library != "core" {
		t.Errorf("got %q, %q, %v", got, plan.Library, err)
	}
}

func TestPackagePrefersTheRootLibrary(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{
		"BUILD.bazel":      lib1("top"),
		"core/BUILD.bazel": lib1("core"),
	})

	_, plan, err := claims.Package(dir, "")
	if err != nil || plan.Library != "top" {
		t.Errorf("got %q, %v", plan.Library, err)
	}
}

func TestPackageIgnoresSampleFolders(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{
		"lib/BUILD.bazel":            lib1("lib"),
		"examples/demo/BUILD.bazel":  lib1("demo"),
		"tests/mir/BUILD.bazel":      lib1("mir"),
		"bazel-out/x/BUILD.bazel":    lib1("out"),
		".cache/BUILD.bazel":         lib1("cache"),
		"node_modules/y/BUILD.bazel": lib1("npm"),
	})

	_, plan, err := claims.Package(dir, "")
	if err != nil || plan.Library != "lib" {
		t.Errorf("got %q, %v", plan.Library, err)
	}
}

func TestPackageChoosesBySimilarName(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"crates/tls/BUILD.bazel":  lib1("tls"),
		"crates/wire/BUILD.bazel": lib1("wire"),
	}

	_, plan, err := claims.Package(tree(t, files), "owner/rattle-tls")
	if err != nil || plan.Library != "tls" {
		t.Errorf("got %q, %v", plan.Library, err)
	}

	_, _, err = claims.Package(tree(t, files), "owner/other")
	if !errors.Is(err, claims.ErrAmbiguous) {
		t.Errorf("err = %v", err)
	}
}

func TestPackageDoesNotHideAnUnprovedLibrary(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{
		"hex/BUILD.bazel": "rattle_library(\n    name = \"hex\",\n    proved = False,\n)\n",
	})

	_, _, err := claims.Package(dir, "")
	if !errors.Is(err, claims.ErrBuild) {
		t.Errorf("err = %v", err)
	}
}

func TestPackageWithoutAnyLibrary(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{"cli/BUILD.bazel": "rattle_binary(\n    name = \"cli\",\n)\n"})

	_, _, err := claims.Package(dir, "")
	if !errors.Is(err, claims.ErrBad) || claims.IsBazel(dir) {
		t.Errorf("err = %v", err)
	}
}

func TestFromSourceReadsASubfolderLibrary(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{"pkg/BUILD.bazel": lib1("pkg")})

	hash := "sha256:309f3cbb242242718db444b03c3710fa317ea62b654fb490e943de31e34d021d"

	out, err := claims.FromSource(dir, hash, "", "")
	if err != nil || len(out) == 0 {
		t.Errorf("out = %s, %v", out, err)
	}
}

func TestPackageInTakesTheNamedFolder(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		"cli/BUILD.bazel":       lib1("cli"),
		"tokenizer/BUILD.bazel": lib1("tokenizer"),
	}

	_, plan, err := claims.PackageIn(tree(t, files), "owner/hognose", "tokenizer")
	if err != nil || plan.Library != "tokenizer" {
		t.Errorf("got %q, %v", plan.Library, err)
	}

	_, _, err = claims.PackageIn(tree(t, files), "owner/hognose", "nope")
	if !errors.Is(err, claims.ErrNoFolder) {
		t.Errorf("err = %v", err)
	}

	_, _, err = claims.Package(tree(t, files), "owner/hognose")

	var several *claims.AmbiguousError
	if !errors.As(err, &several) || len(several.Folders) != 2 {
		t.Errorf("err = %v", err)
	}
}

package ide_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/lock"
)

func TestNoSlipsInCodeThatIsRight(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		"pub struct S<'a> {\n    pub of: &'a [u8],\n    ghost inv: { 0 ≤ 1 },\n}\n",
		"fn f(a: u32) -> u32\n    requires { a ≤ 4 }\n    ensures small { result ≤ 4 }\n{\n    a\n}\n",
		"fn f() {\n    let c = '{';\n    let s = \"}\"; // (\n    let r = r#\"[\"#;\n    /* ) */\n}\n",
		"struct Requires { require: u32 }\nfn f() -> Requires {\n    Requires { require: 1 }\n}\n",
		"fn ensure(x: u32) {}\nfn g(require: bool) {\n    if require { ensure(1) }\n}\n",
		"ghost { from native.List use get_elem?; };\nimpl Model for S {\n    ghost Value = { ℕ × ℕ };\n}\n",
		"fn f() -> Ensure {\n    Ensure {}\n}\n",
		"macro_rules! m {\n    ($e:expr) => { $e };\n}\n",
	} {
		if got := ide.Read("a.rt", text).Slips(); len(got) > 0 {
			t.Errorf("%q: %v", text, got)
		}
	}
}

func TestCrateNameOfALockedPackageResolves(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	user := "use hex::encode;\nfn f() {\n    encode();\n}\n"
	locked := ".rtly/pkgs/github.com/rattlery/rattle-hex/1.0.0/"
	files := map[string]string{
		lock.FileName: string(lock.File{Packages: []lock.Package{
			{
				Name:      "github.com/rattlery/rattle-hex",
				Version:   "1.0.0",
				SHA256:    strings.Repeat("0", 64),
				Publisher: "",
				Signed:    "",
				Module:    "",
				Index:     0,
				Direct:    true,
			},
		}}.Encode()),
		"src/lib.rt":          user,
		locked + "src/lib.rt": "mod all;\npub use all::*;\n",
		locked + "src/all.rt": "pub fn encode() {}\n",
		locked + "BUILD.bazel": "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n" +
			"rattle_library(name = \"hex\", srcs = [\"src/lib.rt\"])\n",
	}

	putAll(t, dir, files)

	project := ide.Open(dir)

	found := func() []ide.Target {
		snapshot, err := project.Wait(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		return snapshot.At(filepath.Join(dir, "src", "lib.rt"), strings.Index(user, "encode();"))
	}

	named := func() bool {
		got := found()

		return len(got) == 1 && strings.Contains(filepath.ToSlash(got[0].File), "rattle-hex")
	}

	if named() {
		t.Errorf("a folder that nothing trusts names the crate: %+v", found())
	}

	project.NameCrates()

	if !named() {
		t.Errorf("want the locked package, got %+v", found())
	}
}

func putAll(t *testing.T, dir string, files map[string]string) {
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

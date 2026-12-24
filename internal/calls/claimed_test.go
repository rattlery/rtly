package calls_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/calls"
)

const libRun = "lib::run"

// judged claims lib with core's own generator, calls it from main and gives each contract.
func judged(t *testing.T, lib, main string) map[string]string {
	t.Helper()

	dir := t.TempDir()
	build := "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n\nrattle_library(\n    name = \"lib\",\n)\n"

	for name, text := range map[string]string{buildFile: build, "src/lib.rt": lib} {
		full := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(full), 0o750)
		if err == nil {
			err = os.WriteFile(full, []byte(text), 0o600)
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	plan, err := claims.Bazel(dir)
	if err != nil {
		t.Fatal(err)
	}

	found := scan(t, map[string]string{mainFile: main},
		calls.Package{Name: "acme/lib", Version: release, Files: os.DirFS(dir)})
	out := map[string]string{}

	for idx := range found.Used {
		found.Used[idx].Judge(plan.Properties)

		for _, item := range found.Used[idx].Functions {
			out[item.Name] = item.Contract
		}
	}

	return out
}

func TestOnlyAFullMatchIsProved(t *testing.T) {
	t.Parallel()

	const proved = " ensures { result ≡ n } { n }\n"

	for name, item := range map[string]struct{ lib, call, want string }{
		"inline module": {
			"pub fn run(n: u32) -> u32 { n }\npub mod checked { pub fn run(n: u32) -> u32" + proved + "}\n",
			libRun, calls.Missing,
		},
		"nested function": {
			"pub fn run(n: u32) -> u32 { n }\npub fn other() { fn run(n: u32) -> u32" + proved + "}\n",
			libRun, calls.Missing,
		},
		"other type": {
			"pub struct A; pub struct B;\nimpl A { pub fn new(n: u32) -> u32" + proved + "}\n" +
				"impl B { pub fn new(n: u32) -> u32 requires { n < 9 } { n } }\n",
			"lib::B::new", calls.Unread,
		},
		"behind cfg": {
			"pub struct A; pub struct B;\nimpl A { pub fn new(n: u32) -> u32" + proved + "}\n" +
				"impl B { #[cfg(target_os = \"linux\")] pub fn new(n: u32) -> u32" + proved + "}\n",
			"lib::B::new", calls.Unread,
		},
		"only one in an inline module": {
			"pub mod checked { pub fn run(n: u32) -> u32" + proved + "}\n", "lib::checked::run", calls.Proved,
		},
		"starred": {
			"pub fn run(n: u32) -> u32 ensures* { result ≡ n } { n }\n", libRun, calls.Written,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got := judged(t, item.lib, "fn main() { "+item.call+"(1); }")
			if got[item.call] != item.want {
				t.Fatal(got)
			}
		})
	}
}

func TestStarredClausesKeepTheBody(t *testing.T) {
	t.Parallel()

	found := scan(t, map[string]string{
		mainFile: "fn a() ensures* { true } { acme_lib::bare(); }\nfn b() requires* { true } { acme_lib::bare(); }",
	}, library())
	if got := listed(&found); got != "acme_lib::bare 2 src/main.rt:1" {
		t.Fatal(got)
	}
}

func TestNoUseIsDropped(t *testing.T) {
	t.Parallel()

	for name, code := range map[string]string{
		"function value": "fn main() { xs.iter().map(acme_lib::bare); }",
		"imported value": "use acme_lib::bare;\nfn main() { let f = bare; f(); }",
		"qualified":      "fn main() { <acme_lib::Table>::len(&t); }",
		"qualified as":   "fn main() { <acme_lib::Table as Default>::default(); }",
		"macro":          "fn main() { acme_lib::twice!(1); }",
		"own macro":      "macro_rules! m { () => { acme_lib::bare() } }\nfn main() {}",
		"item macro":     "thread_local! { static A: u32 = acme_lib::bare(); }",
		"assoc const":    "struct S; impl S { const N: u32 = acme_lib::bare(); }",
		"enum value":     "enum E { A = acme_lib::bare() }",
		"array length":   "struct S { a: [u8; acme_lib::bare()] }",
		"any test":       "#[cfg(any(test, feature = \"x\"))]\nfn main() { acme_lib::bare(); }",
		"a flag":         "fn main() { if requires { acme_lib::bare(); } }",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			found := scan(t, map[string]string{mainFile: code}, library())
			if len(found.Used) == 0 && found.Lost == 0 {
				t.Fatal("neither listed nor counted")
			}

			if found.Lost > 0 && (len(found.Open) != 1 || found.Open[0].Name == "") {
				t.Fatal(found.Open)
			}
		})
	}
}

func TestLettersBeyondASCIIMakeNames(t *testing.T) {
	t.Parallel()

	got := judged(t, "pub fn größe() {}\n", "fn main() { lib::größe(); }")
	if got["lib::größe"] != calls.Missing {
		t.Fatal(got)
	}
}

// unreadable fails the test when a source file of the package is opened.
type unreadable struct {
	fs.FS

	t *testing.T
}

func (u unreadable) Open(name string) (fs.File, error) {
	if strings.HasSuffix(name, ".rt") {
		u.t.Error("opened " + name)
	}

	return u.FS.Open(name) //nolint:wrapcheck // the file system's own error
}

func (u unreadable) Stat(name string) (fs.FileInfo, error) {
	return fs.Stat(u.FS, name) //nolint:wrapcheck // the file system's own error
}

func TestUncalledPackagesAreNotRead(t *testing.T) {
	t.Parallel()

	idle := calls.Package{Name: "acme/idle", Version: "1.0.0", Files: tree(map[string]string{
		buildFile: "rattle_library(\n    name = \"idle\",\n)\n", "lib.rt": "pub fn run() {}\n",
	})}
	idle.Files = unreadable{idle.Files, t}

	scan(t, map[string]string{mainFile: "fn main() { acme_lib::bare(); }"}, library(), idle)
}

func TestOddTextTakesLinearTime(t *testing.T) {
	t.Parallel()

	for name, unit := range map[string][3]string{
		"angles":  {"fn a", "<a,", "() {}"},
		"impls":   {"", "impl<", ""},
		"uses":    {"fn a() { ", "use a::b; b(); ", "}"},
		"long":    {"use ", "a::", ""},
		"nested":  {"use ", "a::{", ""},
		"zeros":   {"", "\x00\xff", ""},
		"quotes":  {"", "'", ""},
		"hashes":  {"", "#", ""},
		"lets":    {"fn a() { ", "let ", "}"},
		"modules": {"", "mod a { ", ""},
		"ghosts":  {"", "ghost ", ""},
		"externs": {"", "extern \"C\" ", ""},
		"globs":   {"", "use a::*; ", "fn a() { b(); c; d(); }"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			const (
				size   = 40 << 10
				growth = 8
				limit  = 2 * growth
				rounds = 8
			)

			took := func(size int) time.Duration {
				text := unit[0] + strings.Repeat(unit[1], size/len(unit[1])) + unit[2]
				start := time.Now()

				scan(t, map[string]string{mainFile: text}, library())

				return time.Since(start)
			}

			small, large := took(size), took(growth*size)

			for round := 1; large > limit*small; round++ {
				if round == rounds {
					t.Fatal(small, large)
				}

				small, large = took(size), min(large, took(growth*size))
			}
		})
	}
}

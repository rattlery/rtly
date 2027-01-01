package ide_test

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
)

const (
	side  = "src/shapes.rt"
	shape = "pub enum Shape {\n    Square(u32),\n    Dot,\n}\n\n"
	sized = "pub struct Side {\n    pub length: u32,\n}\n\n" +
		"pub trait Area {\n    fn area(&self) -> u32;\n}\n\n"
)

// checked is a crate that must check before and after the refactoring at its mark.
type checked struct {
	files tree
	title string
}

func refactorSamples() map[string]checked {
	one := func(text, title string) checked { return checked{files: tree{lib: text}, title: title} }
	signed := "fn f(a: u32, [[]]b: bool) -> u32 {\n    if b { a } else { 0 }\n}\n\n" +
		"pub fn g() -> u32 {\n    f(1, true)\n}\n"

	return map[string]checked{
		"extract_variable": one("pub fn area(w: u32, h: u32) -> u32 {\n"+
			"    [[w.saturating_mul(h)]].saturating_add(1)\n}\n", "Extract variable"),
		"extract_constant": one(
			"pub fn f(a: u32) -> u32 {\n    a.saturating_add([[4u32]])\n}\n",
			"Extract constant",
		),
		"extract_function": one(
			"pub fn f(a: u32, b: u32) -> u32 {\n    [[let c: u32 = a.saturating_add(b);\n"+
				"    let d: u32 = c.saturating_mul(2);]]\n    d\n}\n",
			"Extract function",
		),
		"inline_variable": one("pub fn f(a: u32) -> u32 {\n    let [[]]b = a.saturating_add(1);\n"+
			"    b.saturating_mul(2)\n}\n", "Inline variable `b`"),
		"inline_function": one("fn one(x: u32) -> u32 {\n    x.saturating_add(1)\n}\n\n"+
			"pub fn two(x: u32) -> u32 {\n    [[]]one(x).saturating_mul(2)\n}\n", "Inline function `one`"),
		"parameter_moved": one(signed, "Move parameter `b` left"),
		"parameter_added": one(
			"fn [[]]f(a: u32) -> u32 {\n    a\n}\n\npub fn g() -> u32 {\n    f(1)\n}\n",
			"Add a parameter to `f`",
		),
		"parameter_removed": one("fn f(a: u32, [[]]b: bool) -> u32 {\n    a\n}\n\n"+
			"pub fn g() -> u32 {\n    f(1, true)\n}\n", "Remove parameter `b`"),
		"moved": {files: tree{
			lib: "pub mod shapes;\n\npub fn used() -> u32 {\n    side()\n}\n\n" +
				"pub fn [[]]side() -> u32 {\n    4\n}\n",
			side: "pub const N: u32 = 1;\n",
		}, title: "Move `side` to module `shapes`"},
		"arms": one(
			shape+"pub fn f(s: Shape) -> u32 {\n    match s {\n        Shape::Dot => [[]]0,\n    }\n}\n",
			"Add the missing match arms",
		),
		"methods": one(
			sized+"impl Area for Side {\n    [[]]\n}\n",
			"Add the missing methods of Area",
		),
	}
}

// With RTLY_REFACTOR_OUT set, each sample becomes two Bazel packages that CI checks with Rattle.
func TestRefactoredSamples(t *testing.T) {
	t.Parallel()

	out := os.Getenv("RTLY_REFACTOR_OUT")

	for name, made := range refactorSamples() {
		files := maps.Clone(made.files)
		text, at := marked(t, files[lib])
		files[lib] = text

		// A sample whose original has gaps cannot check before.
		before := name != "arms" && name != "methods"
		after := refactored(t, files, lib, at, made.title)

		if out == "" {
			continue
		}

		if before {
			writeCrate(t, out, name+"_before", files)
		}

		writeCrate(t, out, name, after)
	}

	if out != "" {
		writeWorkspace(t, out)
	}
}

func writeCrate(t *testing.T, out, name string, files tree) {
	t.Helper()

	all := maps.Clone(files)
	all["BUILD.bazel"] = "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n\n" +
		"rattle_library(\n    name = \"" + name + "\",\n    deps = [\"@rattle//library/std\"],\n)\n"
	all[lib] = "#![dialect(Rust)]\n\n" + all[lib]

	writeTree(t, filepath.Join(out, name), all)
}

// writeWorkspace also holds the crate whose macro CI expands.
func writeWorkspace(t *testing.T, out string) {
	t.Helper()

	const macros = "macro_rules! constant {\n    ($name:ident) => {\n" +
		"        pub fn $name() -> u32 {\n            4\n        }\n    };\n}\n\n" +
		"constant!(four);\n"

	writeCrate(t, out, "macro", tree{lib: macros})
	writeTree(t, filepath.Join(out, "macrobin"), tree{
		"BUILD.bazel": "load(\"@rattle//bazel:rules.bzl\", \"rattle_binary\")\n\n" +
			"rattle_binary(\n    name = \"macrobin\",\n    deps = [\n        \"//macro\",\n" +
			"        \"@rattle//library/std\",\n    ],\n)\n",
		"src/main.rt": "#![dialect(Rust)]\n\n" + macros + "\nfn main() {}\n",
	})
	writeTree(t, out, tree{
		"MODULE.bazel": "module(name = \"samples\", version = \"0.1.0\")\n\nbazel_dep(name = \"rattle\")\n" +
			"local_path_override(\n    module_name = \"rattle\",\n    path = \"../rattle-src/rattle\",\n)\n",
		".bazelrc":      "build --define checked=take\n",
		".bazelversion": "9.3.1\n",
	})
}

func writeTree(t *testing.T, dir string, files tree) {
	t.Helper()

	err := os.MkdirAll(dir, 0o750) //nolint:gosec // CI names this folder
	if err != nil {
		t.Fatal(err)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		closed := root.Close()
		if closed != nil {
			t.Error(closed)
		}
	})

	for name, text := range files {
		err = root.MkdirAll(filepath.Dir(filepath.FromSlash(name)), 0o750)
		if err == nil {
			err = root.WriteFile(filepath.FromSlash(name), []byte(text), 0o600)
		}

		if err != nil {
			t.Fatal(err)
		}
	}
}

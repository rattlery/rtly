package gaps_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/gaps"
	"github.com/rattlery/rtly/internal/ide"
)

// findAt is find for the function of a whole path.
func findAt(t *testing.T, finder *gaps.Finder, text, path string) *gaps.Result {
	t.Helper()

	file := ide.Read("lib.rt", text)
	source := finder.Source(file)

	for index := range file.Items {
		if file.Items[index].Path == path {
			return source.Find(t.Context(), &file.Items[index])
		}
	}

	t.Fatalf("no function %s", path)

	return nil
}

func codeGives(t *testing.T, found *gaps.Result, want string) {
	t.Helper()

	if found == nil || len(found.Gaps) == 0 {
		t.Fatal("no gap:", line(found))
	}

	for _, one := range found.Gaps {
		if one.Code != want {
			t.Fatal(line(found))
		}
	}
}

const atMost = "ensures { result ≤ x } "

func TestABareNameIsTheFreeItemNotTheAssociatedOne(t *testing.T) {
	t.Parallel()

	const asked = "fn f(x: u32) -> u32 requires { x ≡ 1 } " + atMost + "{ "

	for path, text := range map[string]string{
		"S::f": "fn g(x: u32) -> u32 { x }\n" +
			"struct S;\nimpl S { fn g(x: u32) -> u32 { 0 }\n" + asked + "g(x) } }",
		"T::f": "fn g(x: u32) -> u32 { x }\n" +
			"trait T { fn g(x: u32) -> u32 { 0 }\n" + asked + "g(x) } }",
		"U::f": "const K: u32 = 1;\nstruct U;\nimpl U { const K: u32 = 0;\n" +
			"fn f(x: u32) -> u32 requires { x ≥ 1 } " + atMost + "{ K } }",
		"V::f": "const K: u32 = 1;\ntrait V { const K: u32 = 0;\n" +
			"fn f(x: u32) -> u32 requires { x ≥ 1 } " + atMost + "{ K } }",
	} {
		codeGives(t, findAt(t, gaps.NewFinder(), text, path), "1")
	}
}

func TestAnAssociatedFunctionIsNotWhatItsBareNameCalls(t *testing.T) {
	t.Parallel()

	found := findAt(t, gaps.NewFinder(), "fn f(x: u32) -> u32 { 1 }\nstruct S;\n"+
		"impl S { fn f(x: u32) -> u32 requires { x ≥ 1 } "+atMost+"{ f(x) } }", "S::f")
	codeGives(t, found, "1")
}

func TestTwoModulesShareNoAnswer(t *testing.T) {
	t.Parallel()

	const asked = "pub fn f(x: u32) -> u32 requires { x ≥ 2 } " + atMost + "{ g() }"

	text := "mod a {\n fn g() -> u32 { 1 }\n " + asked + "\n}\n" +
		"mod b {\n fn g() -> u32 { 2 }\n " + asked + "\n}\n" +
		"mod c { pub mod a {\n fn g() -> u32 { 0 }\n " + asked + "\n} }\n"
	finder := gaps.NewFinder()

	for path, want := range map[string]string{"a::f": "1", "b::f": "2", "c::a::f": "0"} {
		codeGives(t, findAt(t, finder, text, path), want)
	}
}

func TestNoLineWhereANameCouldMeanTwoThings(t *testing.T) {
	t.Parallel()

	const asked = "fn f(x: u32) -> u32 " + atMost

	texts := map[string]string{
		"only the associated one": "struct S;\nimpl S { fn g() -> u32 { 0 }\n" + asked + "{ g() } }",
		"only outside the module": "fn g() -> u32 { 0 }\nmod m {\n" + asked + "{ g() }\n}",
		"only inside a module":    "mod m { pub fn g() -> u32 { 0 } }\n" + asked + "{ g() }",
		"an alias":                "use a::h as g;\nfn g() -> u32 { 0 }\n" + asked + "{ g() }",
		"a glob":                  "use a::*;\n" + asked + "{ let y = Some(x); y.unwrap_or(0) }",
		"a glob in the module":    "mod m { use super::*;\n" + asked + "{ x }\n}",
		"a glob in a contract":    asked + "ghost { use a::*; } { x }",
		"a generic of the impl": "const K: u32 = 0;\nstruct S;\n" +
			"impl<const K: u32> S<K> {\n" + asked + "{ K } }",
		"a generic named as a type": "struct S;\nimpl<u32> S<u32> {\n" + asked + "{ x } }",
		"a local over a function":   "fn g() -> u32 { 0 }\n" + asked + "{ let g = x; g() }",
		"a parameter over a call":   "fn x() -> u32 { 0 }\n" + asked + "{ x() }",
		"a constant in a pattern": "const low: u32 = 0;\n" + asked +
			"{ match x { low => 0, _ => x } }",
		"a macro of the file": "macro_rules! assert { () => {} }\n" + asked + "{ assert!(x < 1); x }",
		"a method of the file": "trait T { fn min(self, other: u32) -> u32; }\n" + asked +
			"{ x.min(1) }",
		"an imported trait":       "use a::Shorter;\n" + asked + "{ x.min(1) }",
		"a result named as input": "fn f(result: u32) -> u32 ensures { result ≤ 7 } { 7 }",
		"a named result as input": "fn f(x: u32) -> (x: u32) ensures { x ≤ 7 } { 7 }",
	}

	for name, text := range texts {
		var found *gaps.Result

		file := ide.Read("lib.rt", text)
		source := gaps.NewFinder().Source(file)

		for index := range file.Items {
			if file.Items[index].Name == "f" {
				found = source.Find(t.Context(), &file.Items[index])
			}
		}

		if found != nil {
			t.Error(name, ":", line(found))
		}
	}
}

func TestLocalsAndNativeGlobsKeepTheLine(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		"fn g() -> u32 { 0 }\nfn f(x: u32) -> u32 requires { x ≥ 1 } " + atMost + "{ let g = 1; g }",
		"use native::data::List::*;\n" +
			"fn f(x: u32) -> u32 requires { x ≥ 1 } " + atMost + "{ 1 }",
		"mod m { use super::*; }\n" +
			"fn f(x: u32) -> u32 requires { x ≥ 1 } " + atMost + "{ x.min(1) }",
	} {
		codeGives(t, find(t, text, "f"), "1")
	}
}

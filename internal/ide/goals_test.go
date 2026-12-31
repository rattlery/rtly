package ide_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/ide"
)

const (
	invariants = "proofs/Invariants.antt"
	oneFn      = "fn three() {}\n"
)

func TestARenameLeavesWhatTheProjectDoesNotDefine(t *testing.T) {
	t.Parallel()

	const spec = "specs/Utf8.antt"

	const text = "from std.Option use Option, none, some\n\n" +
		"pub data Scan : Type 0 where\n" +
		"  done : (chars : List ℕ) → Scan\n\n" +
		"onto : List ℕ → Option (List ℕ) → Option (List ℕ)\n" +
		"onto front (some back) = some (front ++ back)\n" +
		"onto front none = none\n\n" +
		"prepend : List ℕ → Scan → Scan\n" +
		"prepend front (done chars) = done (front ++ chars)\n\n" +
		"key : (major : ℕ) → Key\n" +
		"key major = record { major = major; }\n"

	dir, _, snapshot := crate(t, map[string]string{crateRoot: oneFn, spec: text})
	file := filepath.Join(dir, "specs", "Utf8.antt")

	for _, marker := range []string{"(|some back", "(|done chars"} {
		made := renamedAt(t, snapshot, file, marker, "other")
		if len(made.Edits) != 0 || !strings.Contains(made.Refused, "is defined in this project") {
			t.Errorf("%s: %q %v", marker, made.Refused, made.Edits)
		}
	}

	got := applied(snapshot, renamedAt(t, snapshot, file, "key |major =", "first").Edits)
	if !strings.Contains(got[file], "key first = record { major = first; }") {
		t.Errorf("a label follows its value:\n%s", got[file])
	}

	for _, keyword := range []string{"unfoldable", "abbrev", "open", "elim"} {
		if made := renamedAt(t, snapshot, file, "key |major =", keyword); made.Refused == "" {
			t.Errorf("%s is taken for a name", keyword)
		}
	}
}

func TestAnUnfoldableDeclarationKeepsItsName(t *testing.T) {
	t.Parallel()

	const spec = "specs/Json.antt"

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: oneFn,
		spec: "unfoldable pub Value : (room : ℕ) → Type 0\n" +
			"Value room = List ℕ\n",
	})
	file := filepath.Join(dir, "specs", "Json.antt")

	got := applied(snapshot, renamedAt(t, snapshot, file, "pub |Value", "Json").Edits)
	if !strings.HasPrefix(got[file], "unfoldable pub Json : ") {
		t.Errorf("%s", got[file])
	}
}

func TestAReservedWordNamesAFieldBehindADot(t *testing.T) {
	t.Parallel()

	const source = "src/lib.rt"

	dir, project, snapshot := crate(t, map[string]string{
		source: "pub fn sum(bytes: u32) -> u32 {\n    bytes\n}\n",
		invariants: "from pkg.crate.needs use sum-returns-goal\n\n" +
			"pub sum-returns : sum-returns-goal\n" +
			"sum-returns generics known = known.args.bytes\n",
	})
	lib, proofs := filepath.Join(
		dir,
		"src",
		"lib.rt",
	), filepath.Join(
		dir,
		"proofs",
		"Invariants.antt",
	)

	there := applied(snapshot, renamedAt(t, snapshot, lib, "|bytes: u32", "data").Edits)
	if !strings.HasSuffix(there[proofs], "known.args.data\n") {
		t.Fatalf("%q", there[proofs])
	}

	for file, text := range there {
		project.Edit(file, text)
	}

	snapshot = settled(t, project)

	back := applied(snapshot, renamedAt(t, snapshot, lib, "|data: u32", "bytes").Edits)
	if !strings.HasSuffix(back[proofs], "known.args.bytes\n") {
		t.Errorf("%q", back[proofs])
	}
}

func TestANamedArgumentFollowsOnlyItsOwnBinder(t *testing.T) {
	t.Parallel()

	const laws = "proofs/Laws.antt"

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: oneFn,
		laws: "fits : {k : ℕ} → (x : ℕ) → x ≤ x + k\n" +
			"fits x = refl\n\n" +
			"used : (align : ℕ) → ℕ\n" +
			"used align = (le-div {k = align}, fits {k = align} 1)\n",
	})
	file := filepath.Join(dir, "proofs", "Laws.antt")

	got := applied(snapshot, renamedAt(t, snapshot, file, "fits : {|k", "gap").Edits)
	if !strings.Contains(got[file], "(le-div {k = align}, fits {gap = align} 1)") {
		t.Errorf("%s", got[file])
	}

	got = applied(snapshot, renamedAt(t, snapshot, file, "used |align =", "step").Edits)
	if !strings.Contains(got[file], "(le-div {k = step}, fits {k = step} 1)") {
		t.Errorf("%s", got[file])
	}
}

func TestTheCompilersNamesInProofsFollowARename(t *testing.T) {
	t.Parallel()

	const source = "src/all.rt"

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: globRoot,
		source: "pub struct SortedMap<K> {\n    entries: Vec<K>,\n}\n\n" +
			"impl<K: Ord> SortedMap<K> {\n" +
			"    fn find(&self, key: &K) -> usize {\n" +
			"        let mut lo: usize = 0;\n" +
			"        while lo < self.entries.len() {\n            lo += 1;\n        }\n" +
			"        lo\n    }\n}\n",
		invariants: "from Rattle.map.crate.given use all-impl-SortedMap-K-find-given\n" +
			"from Rattle.map.crate.needs use all-impl-SortedMap-K-find-returns-goal\n" +
			"from std.List use append-nil\n\n" +
			"abbrev pub all-impl-SortedMap-K-find {𝓁} : all-impl-SortedMap-K-find-given {𝓁, _}\n" +
			"all-impl-SortedMap-K-find = record { loop-lo-measure = λ now. now.lo; " +
			"loop-lo = λ now. now.lo ≤ length now.fields_of-self.entries; }\n\n" +
			"pub all-impl-SortedMap-K-find-returns {𝓁} : all-impl-SortedMap-K-find-returns-goal {𝓁}\n" +
			"all-impl-SortedMap-K-find-returns generics known =\n" +
			"    (known.args.key, known.loop-lo.lo, known.borrow-find.new, generics.K.Value, append-nil)\n",
	})
	lib, proofs := filepath.Join(
		dir,
		"src",
		"all.rt",
	), filepath.Join(
		dir,
		"proofs",
		"Invariants.antt",
	)

	for _, one := range []struct{ marker, name, want string }{
		{"fn |find", "seek", "all-impl-SortedMap-K-seek-returns generics known"},
		{"fn |find", "seek", "known.borrow-seek.new"},
		{"impl<|K", "Q", "from Rattle.map.crate.given use all-impl-SortedMap-Q-find-given"},
		{"impl<|K", "Q", "generics.Q.Value"},
		{"let mut |lo", "low", "loop-low-measure = λ now. now.low; loop-low = λ now. now.low ≤"},
		{"let mut |lo", "low", "known.loop-low.low"},
		{"&self, |key", "sought", "known.args.sought"},
		{"    |entries", "held", "now.fields_of-self.held"},
	} {
		got := applied(snapshot, renamedAt(t, snapshot, lib, one.marker, one.name).Edits)
		if !strings.Contains(got[proofs], one.want) ||
			!strings.Contains(got[proofs], "append-nil)") {
			t.Errorf("%s to %s lacks %q:\n%s", one.marker, one.name, one.want, got[proofs])
		}
	}
}

const callsSource, callsSpec, callsLaws = "src/all.rt", "specs/Ring.antt", "proofs/Lib.antt"

func callsCrate(t *testing.T) (func(string) string, *ide.Snapshot) {
	t.Helper()

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: globRoot,
		callsSource: "pub struct Ring {\n    buf: Vec<u8>,\n    len: usize,\n}\n\n" +
			"struct Decoded {\n    cp: u32,\n    len: usize,\n}\n\n" +
			"fn decode(x: u32) -> Decoded {\n    Decoded { cp: x }\n}\n\n" +
			"struct Parser<'a> {\n    text: &'a [u8],\n}\n\n" +
			"impl<'a> Parser<'a> {\n    fn skip(&mut self) {}\n" +
			"    fn hex(&mut self) {\n        let a = 1;\n    }\n}\n\n" +
			"fn double(x: u32) -> u32 {\n    x * 2\n}\n\n" +
			"impl Ring {\n    fn full(&self, x: u32) -> bool {\n" +
			"        let cap = self.buf.len();\n        let one = double(x);\n" +
			"        let two = double(one);\n        self.len == cap\n    }\n}\n\n" +
			"#[cfg(test)]\nmod tests {\n    fn nested() {}\n}\n",
		callsSpec: "pub record Seen : Type 0 where\n  pub cap : ℕ\n",
		callsLaws: "from Rattle.map.crate.given use all-impl-Parser-a-skip-given\n" +
			"from Rattle.map.crate.needs use all-impl-Ring-full-returns-goal\n" +
			"use Rattle.map.crate.types as types\n\n" +
			"abbrev pub all-impl-Parser-a-skip : all-impl-Parser-a-skip-given\n" +
			"all-impl-Parser-a-skip = 1\n\n" +
			"pub all-impl-Ring-full-returns {𝓁} : all-impl-Ring-full-returns-goal {𝓁}\n" +
			"all-impl-Ring-full-returns known =\n" +
			"    (known.len.ensures.value, known.len-cap.is, known.if-len-cap.self-len,\n" +
			"     known.double-2.ensures.value, known.double-then-rest-eq1, known.if-one.cap,\n" +
			"     ap (λ s. s.cap) known.fields_of-self.is,\n" +
			"     ap (λ (t : List types.all-Value). t) known.decode-x.cp)\n\n" +
			"pub nested : ℕ\nnested = 1\n\nuses : ℕ\nuses = laws.nested\n\nheld : ℕ\nheld = d.len\n",
	})

	return func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }, snapshot
}

func TestARenameTellsItsOwnCallsFromThoseOfOtherNames(t *testing.T) {
	t.Parallel()

	path, snapshot := callsCrate(t)

	for _, one := range []struct{ marker, name, want, keeps string }{
		{"fn |double", "twice", "known.twice-2.ensures.value, known.twice-then-rest-eq1", ""},
		{"    |len: usize", "count", "known.if-count-cap.self-count", "known.len.ensures.value, known.len-cap.is"},
		{"let |cap", "limit", "known.len-limit.is, known.if-len-limit.self-len", "s.cap) known"},
		{"let |cap", "limit", "known.if-one.limit", "s.cap) known"},
		{"    |cp: u32", "point", "known.decode-x.point", ""},
		{"let |a", "b", "", "all-impl-Parser-a-skip : all-impl-Parser-a-skip-given"},
		{"fn |nested", "deep", "", "pub nested : ℕ"},
	} {
		got := applied(
			snapshot,
			renamedAt(t, snapshot, path(callsSource), one.marker, one.name).Edits,
		)

		text, changed := got[path(callsLaws)]
		if !changed {
			text = snapshot.File(path(callsLaws)).Text
		}

		if !strings.Contains(text, one.want) || !strings.Contains(text, one.keeps) {
			t.Errorf(
				"%s to %s lacks %q or %q:\n%s",
				one.marker,
				one.name,
				one.want,
				one.keeps,
				text,
			)
		}
	}
}

func TestARenameSaysWhatItLeavesInProofs(t *testing.T) {
	t.Parallel()

	path, snapshot := callsCrate(t)

	notes := renamedAt(t, snapshot, path(callsSource), "    |len: usize", "count").Notes
	if !slices.ContainsFunc(notes, func(note string) bool {
		return strings.Contains(
			note,
			"len is still spelt where rtly cannot tell that it is this one (places: 3, files: 1)",
		) &&
			strings.Contains(note, "first at proofs/Lib.antt line 10")
	}) {
		t.Errorf("what is left in the proofs is not said: %q", notes)
	}

	law := renamedAt(t, snapshot, path(callsLaws), "pub |nested", "deep")

	got := applied(snapshot, law.Edits)[path(callsLaws)]
	if !strings.Contains(got, "pub deep : ℕ") {
		t.Errorf("a law that shares a test's name renames itself: %v", law)
	}

	offset := strings.Index(snapshot.File(path(callsLaws)).Text, "types.all-Value")

	found := snapshot.At(path(callsLaws), offset)
	if len(found) == 1 && found[0].Item.Kind == ide.Local {
		t.Errorf("the type of a lambda's binder is no binder: %v", found)
	}
}

const twoSource = "pub struct A {\n    v: u32,\n}\npub struct B {\n    v: u32,\n}\n" +
	"fn a(x: &A) -> u32 {\n    x.v\n}\nfn b(y: &B) -> u32 {\n    y.v\n}\n" +
	"impl A {\n    fn get(&self) -> u32 {\n        self.v\n    }\n}\n" +
	"impl B {\n    fn get(&self) -> u32 {\n        self.v\n    }\n}\n"

func TestARenameOfOneFieldLeavesTheSameFieldOfAnotherStruct(t *testing.T) {
	t.Parallel()

	const laws = "from Rattle.map.crate.needs use all-a-returns-goal\n" +
		"from Rattle.map.crate.needs use all-b-returns-goal\n" +
		"from Rattle.map.crate.needs use all-impl-A-get-returns-goal\n" +
		"from Rattle.map.crate.needs use all-impl-B-get-returns-goal\n\n" +
		"pub all-a-returns : all-a-returns-goal\n" +
		"all-a-returns known = (known.if-x-v.a, known.x-v.is)\n\n" +
		"pub all-b-returns : all-b-returns-goal\n" +
		"all-b-returns known = (known.if-y-v.a, known.y-v.is, known.fields_of-y.v)\n\n" +
		"pub all-impl-A-get-returns : all-impl-A-get-returns-goal\n" +
		"all-impl-A-get-returns known = known.fields_of-self.v\n\n" +
		"pub all-impl-B-get-returns : all-impl-B-get-returns-goal\n" +
		"all-impl-B-get-returns known = known.fields_of-self.v\n"

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: globRoot, callsSource: twoSource, callsLaws: laws,
	})
	file := filepath.Join(dir, filepath.FromSlash(callsLaws))

	made := renamedAt(t, snapshot, filepath.Join(dir, "src", "all.rt"),
		"    |v: u32,\n}\npub struct B", "val")
	got := applied(snapshot, made.Edits)[file]
	want := strings.NewReplacer(
		"if-x-v.a, known.x-v.is", "if-x-val.a, known.x-val.is",
		"all-impl-A-get-returns known = known.fields_of-self.v",
		"all-impl-A-get-returns known = known.fields_of-self.val",
	).Replace(laws)

	if got != want {
		t.Errorf("only what is known to be of A follows: %q %v", got, made)
	}
}

func TestARenameReadsAProofForItsLambdasOnce(t *testing.T) {
	t.Parallel()

	spec := "pub record Seen : Type 0 where\n  pub cap : ℕ\n"
	laws := "uses = (λ s. s.cap)" + strings.Repeat(" x.cap y.cap", 200) + "\n"

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: globRoot,
		callsSource: "struct R {\n    cap: u32,\n}\n" +
			"fn f(r: R) -> u32 {\n    r.cap\n}\n",
		callsSpec: spec, callsLaws: laws,
	})
	source := filepath.Join(dir, "src", "all.rt")

	for _, name := range []string{"first", "second"} {
		renamedAt(t, snapshot, source, "    |cap: u32", name)
	}

	if more := snapshot.Reread(filepath.Join(dir, filepath.FromSlash(callsLaws))); more != 0 {
		t.Errorf("lexemes read for the lambdas, beyond the file's own: %d", more)
	}
}

func TestARenameWarnsOnlyOfWhatCouldBeTheRenamedThing(t *testing.T) {
	t.Parallel()

	const source = "struct Decoded {\n    len: usize,\n}\n" +
		"fn decode(b: &[u8]) -> Decoded {\n    Decoded { len: b.len() }\n}\n" +
		"fn one(n: u32) -> u32 {\n    n\n}\nfn two(n: u32) -> u32 {\n    n\n}\n" +
		"struct P {}\nstruct Q {}\nimpl P {\n    fn peek(&self) {}\n}\n" +
		"impl Q {\n    fn peek(&self) {}\n}\n"

	const laws = "from Rattle.map.crate.needs use all-decode-returns-goal\n" +
		"from Rattle.map.crate.needs use all-two-returns-goal\n" +
		"from Rattle.map.crate.needs use all-impl-Q-peek-returns-goal\n\n" +
		"pub all-decode-returns : all-decode-returns-goal\n" +
		"all-decode-returns known = (known.len.ensures.value, known.args.b.len,\n" +
		"  d.len)\n\n" +
		"pub all-two-returns : all-two-returns-goal\nall-two-returns known = known.if-n.is\n\n" +
		"pub all-impl-Q-peek-returns : all-impl-Q-peek-returns-goal\n" +
		"all-impl-Q-peek-returns known = known.peek-2.is\n"

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: globRoot, callsSource: source, callsLaws: laws,
	})
	file := filepath.Join(dir, "src", "all.rt")
	warned := func(marker string) string {
		made := renamedAt(t, snapshot, file, marker, "other")
		notes := made.Notes

		return strings.Join(slices.DeleteFunc(notes, func(note string) bool {
			return !strings.HasPrefix(note, "check the proofs")
		}), "")
	}

	got := warned("    |len: usize")
	if !strings.Contains(got, "(places: 1, files: 1), first at proofs/Lib.antt line 7") {
		t.Errorf("only the value of no known type is left to check: %q", got)
	}

	for _, marker := range []string{"fn one(|n", "    fn |peek"} {
		if got := warned(marker); got != "" {
			t.Errorf("%s: the goals of others are none of its: %q", marker, got)
		}
	}
}

func TestARenameLeavesStandardImportsAlone(t *testing.T) {
	t.Parallel()

	const laws = "from std.Nat use id\nfrom std.algebra use Ring as Alg\n\n" +
		"uses = (id, Ring)\n"

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: "pub struct Ring {}\npub fn id() {}\n",
		callsLaws: laws,
	})
	source := filepath.Join(dir, filepath.FromSlash(crateRoot))
	file := filepath.Join(dir, filepath.FromSlash(callsLaws))

	for _, marker := range []string{"fn |id", "struct |Ring"} {
		made := renamedAt(t, snapshot, source, marker, "other")

		got := applied(snapshot, made.Edits)[file]
		if got != "" && (!strings.Contains(got, "use id\n") ||
			!strings.Contains(got, "use Ring as Alg") || !strings.Contains(got, "(id, ")) {
			t.Errorf("%s: what is taken from std keeps its name:\n%s", marker, got)
		}
	}
}

func TestARenameTakesAHandWrittenSizeAlongWithItsType(t *testing.T) {
	t.Parallel()

	const laws = "from Rattle.map.crate.given use all-impl-A-walk-size-type\n\n" +
		"abbrev pub all-impl-A-walk-size : given.all-impl-A-walk-size-type\n" +
		"all-impl-A-walk-size self = 1\n"

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot:   globRoot,
		callsSource: "pub struct A {}\nimpl A {\n    fn walk(&self) {}\n}\n",
		callsLaws:   laws,
	})

	made := renamedAt(t, snapshot, filepath.Join(dir, "src", "all.rt"), "fn |walk", "step")

	got := applied(snapshot, made.Edits)[filepath.Join(dir, filepath.FromSlash(callsLaws))]
	if want := strings.ReplaceAll(laws, "walk", "step"); got != want {
		t.Errorf("the definition goes with its type: %q", got)
	}
}

func TestARenameFollowsAFunctionOfAnInlineModule(t *testing.T) {
	t.Parallel()

	const laws = "from Rattle.map.crate.needs use all-m-helper-returns-goal\n\n" +
		"pub all-m-helper-returns : all-m-helper-returns-goal\nall-m-helper-returns known = known.args.x\n"

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot:   globRoot,
		callsSource: "mod m {\n    pub fn helper(x: u32) -> u32 {\n        x\n    }\n}\n",
		callsLaws:   laws,
	})

	made := renamedAt(t, snapshot, filepath.Join(dir, "src", "all.rt"), "fn |helper", "aid")

	got := applied(snapshot, made.Edits)[filepath.Join(dir, filepath.FromSlash(callsLaws))]
	if want := strings.ReplaceAll(laws, "helper", "aid"); got != want {
		t.Errorf("the goal of the module's function follows: %q %q", got, made.Notes)
	}
}

func TestARenameWarnsWhereALemmaHasNoGoalForASubject(t *testing.T) {
	t.Parallel()

	const source = "struct S {}\nimpl S {\n    fn get(&self) -> u32 {\n        1\n    }\n}\n" +
		"trait T {\n    fn peek(&self);\n}\nfn f(n: u32) -> u32 {\n" +
		"    let mut total = 0;\n    for i in 0..n {\n        total += i;\n    }\n    total\n}\n"

	const laws = "help known = (known.get.value, known.peek.value, known.args.n, known.loop-i.total)\n"

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: globRoot, callsSource: source, callsLaws: laws,
	})
	file := filepath.Join(dir, "src", "all.rt")

	for _, marker := range []string{"    fn |get", "    fn |peek", "fn f(|n", "let mut |total"} {
		notes := strings.Join(renamedAt(t, snapshot, file, marker, "other").Notes, " ")
		if !strings.Contains(notes, "check the proofs") {
			t.Errorf("%s: a miss is said: %q", marker, notes)
		}
	}
}

func TestARenameSkipsOnlyWhatIsSurelyAnother(t *testing.T) {
	t.Parallel()

	const source = "struct Point {\n    v: u32,\n}\nstruct Other {\n    v: u32,\n}\n" +
		"struct Holder {\n    p: Other,\n}\n" +
		"fn shadow(p: Point, x: u32) -> u32 {\n    let x = p;\n    1\n}\n"

	for _, laws := range []string{
		"help p = p.v\n",
		"from Rattle.map.crate.needs use shadow-returns-goal\n\n" +
			"pub shadow-returns : shadow-returns-goal\nshadow-returns known = known.x.v\n",
	} {
		dir, _, snapshot := crate(t, map[string]string{
			crateRoot: globRoot, callsSource: source, callsLaws: laws,
		})

		made := renamedAt(t, snapshot, filepath.Join(dir, "src", "all.rt"), "    |v: u32", "val")

		changed := applied(snapshot, made.Edits)[filepath.Join(dir, filepath.FromSlash(callsLaws))]
		if notes := strings.Join(made.Notes, " "); changed == "" &&
			!strings.Contains(notes, "check the proofs") {
			t.Errorf("a place that may be the field is renamed or said: %q in %q", notes, laws)
		}
	}
}

const (
	sizeName = "size"
	globRoot = "mod all;\npub use all::*;\n"
)

func TestARenameFollowsGivenModulesAndFieldsButNotTheCompilersWords(t *testing.T) {
	t.Parallel()

	const source, spec, laws = "src/all.rt", "specs/Ring.antt", "proofs/Laws.antt"

	const field, held = "    |buf: Vec", "held_in"

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: globRoot,
		source: "pub struct Ring<T> {\n    buf: Vec<T>,\n    cap: usize,\n    ghost fits: { Fits buf },\n}\n\n" +
			"impl<T> Iterator for Ring<T> {\n" +
			"    fn next(&mut self) -> Option<T> {\n        self.buf.pop()\n    }\n}\n\n" +
			"fn half(data: &[u8], value: u8) -> usize {\n" +
			"    let len = data.len();\n    len / 2\n}\n",
		spec: "from Rattle.map.types use all-Ring as Ring\n\n" +
			"fresh : Ring\nfresh = record { buf = []; }\n\n" +
			"held : Ring → List ℕ\nheld ring = ring.buf\n\n" +
			"pub record Copy : Type 0 where\n  pub cap : ℕ\n\ncopy = record { cap = 1; }\n",
		laws: "use Rattle.map.crate.proofs.Other as laws\n" +
			"use Rattle.map.crate.given {𝓁} as given\n\n" +
			"abbrev pub all-half : given.all-half-given\n" +
			"all-half = record { loop-len-measure = λ now. now.len; kept =\n" +
			"    (laws.some-value, known.len-len.is, way.value-is, known.args.value, known.ranges.data-items); }\n\n" +
			"abbrev pub all-half-more : given.all-half-given\n" +
			"all-half-more = given.all-impl-Iterator-for-Ring-T-next-given\n",
	})
	path := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }

	for _, one := range []struct{ marker, name, file, want string }{
		{field, held, source, "ghost fits: { Fits held_in },"},
		{field, held, spec, "record { held_in = []; }"},
		{field, held, spec, "ring.held_in"},
		{"let |len", sizeName, laws, "loop-size-measure = λ now. now.size;"},
		{"let |len", sizeName, laws, "known.len-size.is"},
		{"(|data: &", "bytes", laws, "known.ranges.bytes-items"},
		{"|value: u8", "item", laws, "way.value-is, known.args.item,"},
		{"impl<|T", "Q", laws, "given.all-impl-Iterator-for-Ring-Q-next-given"},
		{"fn |half", "halve", laws, "laws.some-value"},
		{"fn |half", "halve", laws, "abbrev pub all-halve : given.all-halve-given"},
	} {
		got := applied(snapshot, renamedAt(t, snapshot, path(source), one.marker, one.name).Edits)
		if !strings.Contains(got[path(one.file)], one.want) {
			t.Errorf("%s to %s lacks %q:\n%s", one.marker, one.name, one.want, got[path(one.file)])
		}
	}

	kept := applied(
		snapshot,
		renamedAt(t, snapshot, path(source), "    |cap: usize", "limit").Edits,
	)
	if strings.Contains(kept[path(spec)], "limit") {
		t.Errorf("the record of the spec keeps its own field:\n%s", kept[path(spec)])
	}
}

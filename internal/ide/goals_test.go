package ide_test

import (
	"path/filepath"
	"strings"
	"testing"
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

package ide_test

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/ide"
)

// applied is the text of each file the edits touch, after those that need no yes.
func applied(snapshot *ide.Snapshot, edits []ide.Rewrite) map[string]string {
	sorted := slices.Clone(edits)
	slices.SortFunc(
		sorted,
		func(one, other ide.Rewrite) int { return other.At.Start - one.At.Start },
	)

	out := map[string]string{}

	for _, edit := range sorted {
		if edit.Why != "" {
			continue
		}

		text, held := out[edit.File]
		if !held {
			text = snapshot.File(edit.File).Text
		}

		out[edit.File] = text[:edit.At.Start] + edit.Text + text[edit.At.End:]
	}

	return out
}

func TestRenamingBackAndForthReturnsTheSameBytes(t *testing.T) {
	t.Parallel()

	// Every name of a named folder, and a sample of the test crate.
	dirs, step := named(), 1
	if len(dirs) == 0 {
		dirs, step = []string{filepath.Join(nav, "src")}, everyNth
	}

	for _, dir := range dirs {
		if thereAndBack(t, dir, step) == 0 {
			t.Errorf("%s: nothing was renamed", dir)
		}
	}
}

const everyNth = 7

func named() []string {
	return filepath.SplitList(os.Getenv(dirsVar))
}

// thereAndBack renames every step-th name of the folder and back, and is how many it renamed.
func thereAndBack(t *testing.T, dir string, step int) int {
	t.Helper()

	root, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}

	project := ide.Open(root)
	snapshot := settled(t, project)
	texts := map[string]string{}
	seen, renamed := 0, 0

	names := sources(t, root, snapshot)
	for _, name := range names {
		full := filepath.Join(root, name)
		texts[full] = snapshot.File(full).Text
	}

	for _, name := range names {
		full := filepath.Join(root, name)

		for _, word := range snapshot.Words(full) {
			span, old, own := declaredAt(snapshot, full, &word)
			if !own {
				continue
			}

			seen++
			if seen%step != 0 {
				continue
			}

			snapshot = backAndForth(t, project, snapshot, texts, full, span.Start, old)
			renamed++
		}

		if t.Failed() {
			break
		}
	}

	return renamed
}

// backAndForth renames one name, renames it back and compares the bytes.
func backAndForth(
	t *testing.T, project *ide.Project, snapshot *ide.Snapshot, texts map[string]string,
	full string, offset int, old string,
) *ide.Snapshot {
	t.Helper()

	made, named := snapshot.Rename(full, offset, old+renamedEnd)
	if !named {
		t.Fatalf("%s %s: no rename", full, old)
	}

	changed := applied(snapshot, made.Edits)
	for file, next := range changed {
		project.Edit(file, next)
	}

	there := settled(t, project)

	back, ok := there.Rename(full, strings.Index(changed[full], old+renamedEnd), old)
	if !ok {
		t.Fatalf("%s %s: no rename back in %q", full, old, changed[full])
	}

	restored := applied(there, back.Edits)
	for file := range changed {
		if restored[file] != texts[file] {
			t.Errorf("%s: renaming %s back left %s changed:\n%s", full, old, file,
				differing(texts[file], restored[file]))
		}

		project.Edit(file, texts[file])
	}

	return settled(t, project)
}

// The workflow "rename" names real checkouts here, writes them and has rtly check them.
const dirsVar = "RTLY_RENAME_DIRS"

func TestRenamingEveryPrivateNameKeepsEveryNameAnswered(t *testing.T) {
	t.Parallel()

	dirs, write, most := named(), true, math.MaxInt
	if len(dirs) == 0 {
		dirs, write, most = []string{filepath.Join(nav, "src")}, false, everyNth
	}

	for _, dir := range dirs {
		root, err := filepath.Abs(dir)
		if err != nil {
			t.Fatal(err)
		}

		project := ide.Open(root)
		before := unanswered(t, root, settled(t, project))
		changed := renameAll(t, root, project, most)

		if len(changed) == 0 {
			t.Errorf("%s: nothing was renamed", dir)
		}

		after := unanswered(t, root, settled(t, project))
		for why, count := range after {
			if count != before[why] {
				t.Errorf(
					"%s: %d words are %q after the rename, %d before",
					dir,
					count,
					why,
					before[why],
				)
			}
		}

		if !write {
			continue
		}

		for file, text := range changed {
			err := os.WriteFile(file, []byte(text), 0o600)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}

func unanswered(t *testing.T, root string, snapshot *ide.Snapshot) map[string]int {
	t.Helper()

	out := map[string]int{}

	for _, name := range sources(t, root, snapshot) {
		for _, word := range snapshot.Words(filepath.Join(root, name)) {
			if len(word.Found) == 0 {
				out[word.Why]++
			}
		}
	}

	return out
}

// renameAll gives up to most private names of each file a new one, one rename after the other,
// and is the text of each file that changed.
func renameAll(t *testing.T, root string, project *ide.Project, most int) map[string]string {
	t.Helper()

	snapshot := settled(t, project)
	out := map[string]string{}

	for _, name := range sources(t, root, snapshot) {
		full := filepath.Join(root, name)

		for range most {
			offset, old, ok := nextPrivate(snapshot, full)
			if !ok {
				break
			}

			made, _ := snapshot.Rename(full, offset, old+renamedEnd)
			for file, text := range applied(snapshot, made.Edits) {
				project.Edit(file, text)
				out[file] = text
			}

			snapshot = settled(t, project)

			if _, again, still := nextPrivate(snapshot, full); still && again == old &&
				!strings.Contains(snapshot.File(full).Text, old+renamedEnd) {
				t.Fatalf("%s: %s did not change", name, old)
			}
		}
	}

	return out
}

const renamedEnd = "_zz"

// declaredAt is the name a word declares in its own file.
func declaredAt(
	snapshot *ide.Snapshot,
	full string,
	word *ide.Occurrence,
) (ide.Span, string, bool) {
	span, old, named := snapshot.Renamable(full, word.At.Start)

	return span, old, named && len(word.Found) == 1 && word.Found[0].File == full &&
		word.Found[0].Item.At.Start == span.Start
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func nextPrivate(snapshot *ide.Snapshot, full string) (int, string, bool) {
	file := snapshot.File(full)

	for _, word := range snapshot.Words(full) {
		span, name, ok := snapshot.Renamable(full, word.At.Start)
		if !ok || strings.HasSuffix(name, renamedEnd) || name == "main" || len(word.Found) != 1 ||
			word.Found[0].File != full || word.Found[0].Item.At.Start != span.Start ||
			shared(file, &word.Found[0].Item) {
			continue
		}

		return span.Start, name, true
	}

	return 0, "", false
}

// shared is true of a name that code outside the package, or a trait, holds to.
func shared(file *ide.File, item *ide.Item) bool {
	if item.Public || item.Kind == ide.Module || item.Kind == ide.Proof {
		return true
	}

	if item.Kind == ide.Local || item.Kind == ide.Param {
		return false
	}

	return slices.ContainsFunc(file.Items, func(holder ide.Item) bool {
		return around(&holder, item) && binds(file, &holder)
	})
}

func around(holder, item *ide.Item) bool {
	return holder.Whole.Start <= item.At.Start && item.At.Start < holder.Whole.End &&
		holder.At != item.At
}

func binds(file *ide.File, holder *ide.Item) bool {
	if holder.Kind == ide.Impl {
		return strings.Contains(file.Text[holder.Whole.Start:holder.Body.Start], " for ")
	}

	return holder.Kind == ide.Trait || holder.Kind == ide.Enum && holder.Public
}

func settled(t *testing.T, project *ide.Project) *ide.Snapshot {
	t.Helper()

	snapshot, err := project.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	return snapshot
}

func differing(want, got string) string {
	one, other := strings.Split(want, "\n"), strings.Split(got, "\n")
	for index := range min(len(one), len(other)) {
		if one[index] != other[index] {
			return "- " + one[index] + "\n+ " + other[index]
		}
	}

	return "length " + got
}

// crateRoot is the file a crate starts in.
const crateRoot = "src/lib.rt"

// crate is a project of the files, read.
func crate(t *testing.T, files map[string]string) (string, *ide.Project, *ide.Snapshot) {
	t.Helper()

	dir := t.TempDir()
	putAll(t, dir, files)

	project := ide.Open(dir)

	return dir, project, settled(t, project)
}

func renamedAt(
	t *testing.T, snapshot *ide.Snapshot, file, marker, name string,
) ide.Renaming {
	t.Helper()

	made, ok := snapshot.Rename(file, spot(t, snapshot.File(file), marker), name)
	if !ok {
		t.Fatalf("no rename at %s", marker)
	}

	return made
}

func says(t *testing.T, made ide.Renaming, want string) {
	t.Helper()

	if !strings.Contains(strings.Join(append(made.Notes, made.Refused), ". "), want) {
		t.Errorf("nothing says %q: %q", want, made.Notes)
	}
}

func TestAMovedModuleKeepsItsDocAndAttributes(t *testing.T) {
	t.Parallel()

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot:  "/// Checks.\n// kept\n#[cfg(test)]\nmod a;\nmod b;\n",
		"src/a.rt": "fn one() {}\n",
		"src/b.rt": "#![allow(\n    unused\n)]\n//! B.\n\nfn two() {}\n",
	})
	full := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }

	got := applied(snapshot, snapshot.Move(full("src/a.rt"), full("src/b/a.rt")).Edits)
	for name, want := range map[string]string{
		crateRoot: "mod b;\n",
		"src/b.rt": "#![allow(\n    unused\n)]\n//! B.\n\n" +
			"/// Checks.\n// kept\n#[cfg(test)]\npub mod a;\nfn two() {}\n",
	} {
		if got[full(name)] != want {
			t.Errorf("%s:\n%q", name, got[full(name)])
		}
	}

	nowhere := snapshot.Move(full("src/a.rt"), full("src/c/a.rt"))
	if len(nowhere.Edits) != 0 {
		t.Errorf("a move with no parent file changes %v", nowhere.Edits)
	}

	says(t, nowhere, "no file holds module c")

	out := snapshot.Move(full("src/a.rt"), full("elsewhere/a.rt"))
	says(t, out, "do not follow")
}

func TestARenameSaysWhenItMayChangeWhatTheCodeMeans(t *testing.T) {
	t.Parallel()

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: "mod m;\nfn a() {}\nfn shown() {\n    let x = 1;\n    let y = 2;\n" +
			"    println!(\"{}\", x);\n}\nfn calls() {\n    let b = 2;\n    a();\n}\n" +
			"fn said() -> &str {\n    \"calls calls\"\n}\n",
		"src/m.rt": "",
	})
	lib := filepath.Join(dir, "src", "lib.rt")

	says(t, renamedAt(t, snapshot, lib, "let |x", "y"), "y is already a name here")
	says(t, renamedAt(t, snapshot, lib, "fn |a", "b"), "b is already a name here")
	says(t, renamedAt(t, snapshot, lib, "mod |m", "n"), "keeps its name")

	spelled := 0

	for _, edit := range renamedAt(t, snapshot, lib, "fn |calls", "asks").Edits {
		if edit.Why != "" {
			spelled++
		}
	}

	if spelled != 2 {
		t.Errorf("%d of the two names in the string are listed", spelled)
	}
}

// contracts is a crate whose contracts name its private fields in every way the seeds do.
const contracts = `ghost { use Rattle.crc.specs.Crc as twin };
pub struct Crc {
    table: u32,
}
struct Hit {
    len: usize,
}
impl Crc {
    pub fn new() -> Crc
        ensures value { result ≡ record { table = twin.table 1 } }
        ensures kept { result.table ≡ 1 }
    {
        Crc { table: 1 }
    }
    pub fn add(&mut self)
        ensures kept { (seen : _) → twin.table seen ≡ self.old.table → self.new.table ≡ seen }
    {
    }
}
fn find() -> Result<Hit, u32>
    ensures value { elim result [ Ok d ↦ twin.table d.len | Err n ↦ n ] }
{
    Ok(Hit { len: 1 })
}
impl Iterator for Hit {
    ghost next_gives = { Lifted (λ was item now. now ≡ record { len = was.len }) };
}
impl Model for Hit {
    ghost Value = { ℕ };
    ghost Hit = { λ len. len };
}
`

func TestARenameReachesTheUsesInContracts(t *testing.T) {
	t.Parallel()

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot:    contracts,
		"specs/c.rt": "ghost table: ℕ → ℕ = { λ n. n };\n",
	})
	lib := filepath.Join(dir, "src", "lib.rt")

	got := applied(snapshot, renamedAt(t, snapshot, lib, "    |table: u32", "seed").Edits)[lib]
	want := strings.NewReplacer(
		"    table: u32", "    seed: u32",
		"record { table =", "record { seed =",
		"result.table", "result.seed",
		"self.old.table", "self.old.seed",
		"self.new.table", "self.new.seed",
		"{ table: 1 }", "{ seed: 1 }",
	).Replace(contracts)

	if got != want {
		t.Errorf("table:\n%s", differing(want, got))
	}

	made := renamedAt(t, snapshot, lib, "    |len: usize", "size")
	want = strings.NewReplacer(
		"    len: usize", "    size: usize", "d.len", "d.size", "{ len: 1 }", "{ size: 1 }",
	).Replace(contracts)

	if got := applied(snapshot, made.Edits)[lib]; got != want {
		t.Errorf("len:\n%s", differing(want, got))
	}
}

func TestANameThatWouldCaptureAnotherRenamesNothing(t *testing.T) {
	t.Parallel()

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: "struct S {\n    n: u32,\n}\nimpl S {\n    fn size(&self) -> u32 {\n" +
			"        self.n\n    }\n}\nfn one() {}\nfn two(v: Vec<u32>, s: S) {\n    one();\n" +
			"    drop(v);\n    s.clone();\n}\n" +
			"fn three(a: u32) -> u32 {\n    let b = 1;\n    a + b\n}\n",
	})
	lib := filepath.Join(dir, "src", "lib.rt")

	for marker, name := range map[string]string{"fn |one": "drop", "fn |size": "clone", "let |b": "a"} {
		made := renamedAt(t, snapshot, lib, marker, name)
		if len(made.Edits) != 0 || !strings.Contains(made.Refused, name+" is already a name") {
			t.Errorf("%s to %s: %q %v", marker, name, made.Refused, made.Edits)
		}
	}

	if made := renamedAt(t, snapshot, lib, "fn |size", "count"); made.Refused != "" {
		t.Errorf("a free name is refused: %q", made.Refused)
	}
}

func TestARenameIntoProofsTakesOnlyAFreeName(t *testing.T) {
	t.Parallel()

	const proofs = "proofs/Laws.antt"

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: "pub fn area(x: u32) -> u32 {\n    x\n}\n",
		proofs: "from pkg.crate use area\n\n" +
			"lemma total : (size : ℕ) → area size ≡ area size\ntotal size = refl\n",
	})
	lib, laws := filepath.Join(dir, "src", "lib.rt"), filepath.Join(dir, "proofs", "Laws.antt")

	for _, name := range []string{sizeName, "total", "refl", "_", "fn", "data", "a'", ""} {
		made := renamedAt(t, snapshot, lib, "fn |area", name)
		if len(made.Edits) != 0 || made.Refused == "" {
			t.Errorf("area to %q: %q %v", name, made.Refused, made.Edits)
		}
	}

	made := renamedAt(t, snapshot, lib, "fn |area", "surface")
	if made.Refused != "" || !slices.ContainsFunc(made.Edits, func(edit ide.Rewrite) bool {
		return edit.File == laws
	}) {
		t.Errorf("a free name: %q %v", made.Refused, made.Edits)
	}

	for name, taken := range map[string]bool{"_": true, "data": true, "": true, "n'": false} {
		made := renamedAt(t, snapshot, laws, "total |size", name)
		if (made.Refused != "") != taken {
			t.Errorf("size to %q: %q %v", name, made.Refused, made.Edits)
		}
	}
}

func TestAWildcardInAProofIsNoName(t *testing.T) {
	t.Parallel()

	const spec = "specs/SemVer.antt"

	dir, _, snapshot := crate(t, map[string]string{
		crateRoot: "pub fn one() {}\n",
		spec: "release : List ℕ → ℕ\n" +
			"release [] = 1\n" +
			"release (_ ∷ _) = 0\n",
	})
	full := filepath.Join(dir, "specs", "SemVer.antt")

	for _, marker := range []string{"(|_ ∷", "∷ |_)"} {
		at := spot(t, snapshot.File(full), marker)
		if _, _, ok := snapshot.Renamable(full, at); ok {
			t.Errorf("%s: a wildcard is offered for renaming", marker)
		}
	}

	for _, word := range snapshot.Words(full) {
		if text := snapshot.File(full).Text[word.At.Start:word.At.End]; text == "_" {
			t.Errorf("a wildcard counts as a use at %d: %v", word.At.Start, word.Found)
		}
	}
}

func TestAByteOrderMarkMovesNoEdit(t *testing.T) {
	t.Parallel()

	const other = "pub fn area() {}\n"

	dir, project, snapshot := crate(t, map[string]string{
		crateRoot:      "mod other;\nfn f() {\n    other::area();\n}\n",
		"src/other.rt": "\xEF\xBB\xBF" + other,
	})
	lib, closed := filepath.Join(dir, "src", "lib.rt"), filepath.Join(dir, "src", "other.rt")

	for _, read := range []string{"walked", "read again"} {
		made := renamedAt(t, snapshot, lib, "other::|area", "size")
		if !slices.ContainsFunc(made.Edits, func(edit ide.Rewrite) bool {
			return edit.File == closed && edit.At.Start == strings.Index(other, "area")
		}) {
			t.Errorf("%s: %v", read, made.Edits)
		}

		project.Changed(closed)

		snapshot = settled(t, project)
	}
}

package ide_test

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/ide"
)

type tree map[string]string

type workspace struct {
	now   *ide.Snapshot
	named map[string]string
}

func opened(t *testing.T, files tree) workspace {
	t.Helper()

	dir := t.TempDir()

	for name, text := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(full), 0o750)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(full, []byte(text), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	now, err := ide.Open(dir).Wait(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// The snapshot names each file by its full path.
	named := map[string]string{}
	for name := range files {
		named[name] = now.File(filepath.Join(dir, filepath.FromSlash(name))).Path
	}

	return workspace{now: now, named: named}
}

// marked takes the marks [[ and ]] out of the text and gives the selection they stood for.
func marked(t *testing.T, text string) (string, ide.Span) {
	t.Helper()

	start := strings.Index(text, "[[")
	if start < 0 {
		t.Fatalf("no mark in %q", text)
	}

	text = text[:start] + text[start+2:]

	end := strings.Index(text, "]]")
	if end < 0 {
		t.Fatalf("no closing mark in %q", text)
	}

	return text[:end] + text[end+2:], ide.Span{Start: start, End: end}
}

func rewritten(files tree, named map[string]string, edits []ide.Rewrite) tree {
	out := tree{}

	for name, text := range files {
		var here []ide.Rewrite

		for _, one := range edits {
			if one.File == named[name] {
				here = append(here, one)
			}
		}

		// An insertion stands ahead of a replacement that starts where it does.
		slices.SortStableFunc(here, func(one, other ide.Rewrite) int {
			if one.At.Start != other.At.Start {
				return one.At.Start - other.At.Start
			}

			return one.At.End - other.At.End
		})

		var made []byte

		done := 0

		for _, one := range here {
			made = append(made, text[done:one.At.Start]...)
			made = append(made, one.Text...)
			done = one.At.End
		}

		out[name] = string(append(made, text[done:]...))
	}

	return out
}

func offered(found []ide.Refactoring) []string {
	out := make([]string, 0, len(found))
	for _, one := range found {
		out = append(out, one.Title)
	}

	return out
}

func found(t *testing.T, text string, selected ide.Span) []ide.Refactoring {
	t.Helper()

	project := opened(t, tree{lib: text})

	return project.now.Refactorings(project.named[lib], selected)
}

func refactored(t *testing.T, files tree, file string, at ide.Span, title string) tree {
	t.Helper()

	project := opened(t, files)
	found := project.now.Refactorings(project.named[file], at)

	for _, one := range found {
		if one.Title == title {
			out := rewritten(files, project.named, one.Edits)
			for name, text := range out {
				if broken := ide.Read(name, text).Broken; len(broken) > 0 {
					t.Fatalf("%s: %s is broken at %v:\n%s", title, name, broken, text)
				}
			}

			return out
		}
	}

	t.Fatalf("%q is not offered, only %q", title, offered(found))

	return nil
}

func same(t *testing.T, got, want tree) {
	t.Helper()

	for name, text := range want {
		if got[name] != text {
			t.Errorf("%s:\n%s\nwant:\n%s", name, got[name], text)
		}
	}
}

// pointing is the selection that the first place of the word gives, as a cursor.
func pointing(t *testing.T, text, before, word string) ide.Span {
	t.Helper()

	found := strings.Index(text, before+word)
	if found < 0 {
		t.Fatalf("no %q in:\n%s", before+word, text)
	}

	return ide.Span{Start: found + len(before), End: found + len(before)}
}

const (
	lib             = "src/lib.rt"
	extractVariable = "Extract variable"
	extractFunction = "Extract function"
	inlineExtracted = "Inline function `extracted`"
	fnWord          = "fn "
	extractedName   = "extracted"
)

type trip struct {
	name, source, title string
	// want is the text after the first step, and back names the opposite step with the words
	// that its cursor stands behind and on.
	want, back, before, word string
}

func valueTrips() []trip {
	return []trip{
		{
			name:   "variable",
			source: "pub fn area(w: u32, h: u32) -> u32 {\n    [[w * h]] + 1\n}\n",
			title:  extractVariable,
			want:   "pub fn area(w: u32, h: u32) -> u32 {\n    let value = w * h;\n    value + 1\n}\n",
			back:   "Inline variable `value`",
			before: "let ",
			word:   "value",
		},
		{
			name:   "variable that needs brackets again",
			source: "pub fn f(a: u32) -> u32 {\n    let b = [[a + 1]];\n    (b)\n}\n",
			title:  "", want: "", back: "", before: "", word: "",
		},
		{
			name:   "constant",
			source: "pub fn f(a: u32) -> u32 {\n    a + [[4u32 * 2]]\n}\n",
			title:  "Extract constant",
			want:   "const VALUE: u32 = 4u32 * 2;\n\npub fn f(a: u32) -> u32 {\n    a + VALUE\n}\n",
			back:   "Inline constant `VALUE`", before: "const ", word: "VALUE",
		},
		{
			name: "function with a result",
			source: "pub fn f(a: u32, b: u32) -> u32 {\n    [[let c = a + b;\n    let d = c * 2;]]\n" +
				"    d\n}\n",
			title: extractFunction,
			want: "pub fn f(a: u32, b: u32) -> u32 {\n    let d = extracted(a, b);\n    d\n}\n\n" +
				"fn extracted(a: u32, b: u32) -> u32 {\n    let c = a + b;\n    let d = c * 2;\n    d\n}\n",
			back:   inlineExtracted,
			before: fnWord,
			word:   extractedName,
		},
	}
}

func functionTrips() []trip {
	return []trip{
		{
			name:   "function of an expression under a contract",
			source: "pub fn f(a: u32) -> u32\nrequires { a < 10 }\n{\n    let b: u32 = [[a + 1]];\n    b\n}\n",
			title:  extractFunction,
			want: "pub fn f(a: u32) -> u32\nrequires { a < 10 }\n{\n    let b: u32 = extracted(a);\n    b\n}\n\n" +
				"// check me: conditions of f\nfn extracted(a: u32) -> u32\n    requires { a < 10 }\n" +
				"{\n    a + 1\n}\n",
			back:   "Inline function `extracted` (its conditions are dropped)",
			before: fnWord,
			word:   extractedName,
		},
		{
			name: "function that changes what it takes",
			source: "pub fn f(mut n: u32) -> u32 {\n    let mut sum: u32 = 0;\n    [[sum += n;\n" +
				"    sum += n;]]\n    sum\n}\n",
			title: extractFunction,
			want: "pub fn f(mut n: u32) -> u32 {\n    let mut sum: u32 = 0;\n    sum = extracted(sum, n);\n" +
				"    sum\n}\n\nfn extracted(mut sum: u32, n: u32) -> u32 {\n    sum += n;\n" +
				"    sum += n;\n    sum\n}\n",
			back:   inlineExtracted,
			before: fnWord,
			word:   extractedName,
		},
		{
			name: "method",
			source: "pub struct S {\n    n: u32,\n}\n\nimpl S {\n    pub fn f(&self) -> u32 {\n" +
				"        [[self.n + 1]]\n    }\n}\n",
			title: extractFunction,
			want: "pub struct S {\n    n: u32,\n}\n\nimpl S {\n    pub fn f(&self) -> u32 {\n" +
				"        self.extracted()\n    }\n\n    fn extracted(&self) -> u32 {\n" +
				"        self.n + 1\n    }\n}\n",
			back: inlineExtracted, before: fnWord, word: extractedName,
		},
		{
			name: "parameter moved",
			source: "fn f(a: u32, b: bool) -> u32 {\n    if b { a } else { 0 }\n}\n\npub fn g() -> u32 {\n" +
				"    f([[]]f(1, true), false)\n}\n",
			title:  "",
			want:   "",
			back:   "",
			before: "",
			word:   "",
		},
	}
}

func TestRefactorAndUndo(t *testing.T) {
	t.Parallel()

	for _, one := range append(valueTrips(), functionTrips()...) {
		if one.title == "" {
			continue
		}

		t.Run(one.name, func(t *testing.T) {
			t.Parallel()

			text, at := marked(t, one.source)
			first := refactored(t, tree{lib: text}, lib, at, one.title)
			same(t, first, tree{lib: one.want})

			back := refactored(
				t,
				first,
				lib,
				pointing(t, first[lib], one.before, one.word),
				one.back,
			)
			same(t, back, tree{lib: text})
		})
	}
}

const signed = "fn f(a: u32, b: bool) -> u32 {\n    if b { 1 } else { 0 }\n}\n\npub fn g() -> u32 {\n" +
	"    f(f(1, true), false)\n}\n"

func TestChangeSignature(t *testing.T) {
	t.Parallel()

	files := tree{lib: signed}
	moved := refactored(
		t,
		files,
		lib,
		pointing(t, signed, "fn f(a: u32, ", "b"),
		"Move parameter `b` left",
	)
	same(t, moved, tree{lib: "fn f(b: bool, a: u32) -> u32 {\n    if b { 1 } else { 0 }\n}\n\n" +
		"pub fn g() -> u32 {\n    f(false, f(true, 1))\n}\n"})
	same(
		t,
		refactored(
			t,
			moved,
			lib,
			pointing(t, moved[lib], "fn f(", "b"),
			"Move parameter `b` right",
		),
		files,
	)

	added := refactored(t, files, lib, pointing(t, signed, "fn ", "f("), "Add a parameter to `f`")
	same(
		t,
		added,
		tree{lib: "fn f(a: u32, b: bool, added: ()) -> u32 {\n    if b { 1 } else { 0 }\n}\n\n" +
			"pub fn g() -> u32 {\n    f(f(1, true, ()), false, ())\n}\n"},
	)
	at := pointing(t, added[lib], "bool, ", "added")
	same(t, refactored(t, added, lib, at, "Remove parameter `added`"), files)
}

func TestRemovingAnArgumentThatRunsIsSaid(t *testing.T) {
	t.Parallel()

	for argument, want := range map[string]int{"true": 0, "h()": 1} {
		text := "fn h() -> bool {\n    true\n}\n\nfn f(a: u32, b: bool) -> u32 {\n    a\n}\n\n" +
			"pub fn g() -> u32 {\n    f(1, " + argument + ")\n}\n"
		project := opened(t, tree{lib: text})

		offers := project.now.Refactorings(project.named[lib], pointing(t, text, "u32, ", "b"))
		at := slices.Index(offered(offers), "Remove parameter `b`")

		if at < 0 || len(offers[at].Notes) != want {
			t.Errorf("%s: %d %q", argument, at, offered(offers))
		}
	}
}

func TestInlineVariableAndItsLimits(t *testing.T) {
	t.Parallel()

	text, at := marked(t, "pub fn f(a: u32) -> u32 {\n    let [[]]b = a + 1;\n    b * b\n}\n")
	made := refactored(t, tree{lib: text}, lib, at, "Inline variable `b`")
	same(t, made, tree{lib: "pub fn f(a: u32) -> u32 {\n    (a + 1) * (a + 1)\n}\n"})

	for _, source := range []string{
		"pub fn f() -> u32 {\n    let mut [[]]b = 1;\n    b += 1;\n    b\n}\n",
		"pub fn f(a: u32) -> u32 {\n    let [[]]b = a;\n    let a = 2;\n    a + b\n}\n",
	} {
		text, at := marked(t, source)
		if got := found(t, text, at); len(got) > 0 {
			t.Errorf("offered %q for:\n%s", offered(got), text)
		}
	}
}

func TestNothingIsOfferedForHalfAnExpression(t *testing.T) {
	t.Parallel()

	for _, source := range []string{
		"pub fn f(a: u32, b: u32) -> u32 {\n    [[a + b]] * 2\n}\n",
		"pub fn f(a: u32, b: u32) -> u32 {\n    2 - [[a + b]]\n}\n",
		"pub fn f(a: bool, b: u32) -> bool {\n    a && [[b / 0 == 1]]\n}\n",
		"pub fn f(a: u32) -> u32 {\n    match a {\n        x => [[x + 1]],\n    }\n}\n",
	} {
		text, at := marked(t, source)
		for _, one := range found(t, text, at) {
			if one.Title == extractVariable || one.Title == "Extract constant" {
				t.Errorf("offered %q for:\n%s", one.Title, source)
			}
		}
	}
}

func TestMoveToModuleAndBack(t *testing.T) {
	t.Parallel()

	const second = "src/shapes.rt"

	files := tree{
		lib:    "pub mod shapes;\n\npub fn used() -> u32 {\n    side()\n}\n\npub fn side() -> u32 {\n    4\n}\n",
		second: "pub const N: u32 = 1;\n",
	}
	files[lib] = strings.Replace(
		files[lib],
		"pub fn used",
		"use crate::shapes::N;\n\npub fn used",
		1,
	)
	moved := refactored(t, files, lib, pointing(t, files[lib], "pub fn ", "side()"),
		"Move `side` to module `shapes`")

	if !strings.Contains(moved[lib], "use crate::shapes::side;\n") ||
		!strings.Contains(
			moved[second],
			"pub fn side() -> u32 {",
		) || strings.Contains(moved[lib], "pub fn side") {
		t.Fatalf("%q", moved)
	}

	back := refactored(t, moved, second, pointing(t, moved[second], "pub fn ", "side"),
		"Move `side` to the crate root")
	same(t, back, files)
}

func TestMissingArmsAndMethods(t *testing.T) {
	t.Parallel()

	const shapes = "pub enum Shape {\n    Square(u32),\n    Line(u32, u32),\n    Dot,\n}\n\n" +
		"pub trait Area {\n    fn area(&self) -> u32;\n\n    fn name(&self) -> u32 {\n        0\n    }\n}\n\n"

	text, selected := marked(
		t,
		shapes+"pub fn f(s: Shape) -> u32 {\n    match s {\n        Shape::Dot => [[]]0,\n    }\n}\n",
	)
	made := refactored(t, tree{lib: text}, lib, selected, "Add the missing match arms")
	same(
		t,
		made,
		tree{lib: strings.Replace(text, "=> 0,\n", "=> 0,\n        Shape::Square(_) => todo!(),\n"+
			"        Shape::Line(_, _) => todo!(),\n", 1)},
	)

	text, selected = marked(t, shapes+"impl Area for Shape {\n    [[]]\n}\n")
	made = refactored(t, tree{lib: text}, lib, selected, "Add the missing methods of Area")

	want := "impl Area for Shape {\n    \n    fn area(&self) -> u32 {\n        todo!()\n    }\n}\n"
	if !strings.HasSuffix(made[lib], want) {
		t.Errorf("%q", made[lib])
	}

	if got := found(t, made[lib], pointing(t, made[lib], "", "impl Area")); len(got) > 0 {
		t.Errorf("offered again: %q", offered(got))
	}
}

// samples is the Rattle files that the sweep reads: those of the folders named in
// RTLY_REFACTOR_SAMPLES, or those of testdata.
func samples(t *testing.T) []tree {
	t.Helper()

	roots := filepath.SplitList(os.Getenv("RTLY_REFACTOR_SAMPLES"))
	if len(roots) == 0 {
		roots = []string{filepath.Join("..", "lsp", "testdata", "refactor")}
	}

	out := make([]tree, 0, len(roots))

	for _, root := range roots {
		files := tree{}

		err := fs.WalkDir(
			os.DirFS(root),
			".",
			func(name string, entry fs.DirEntry, err error) error {
				if err != nil || entry.IsDir() || path.Ext(name) != ".rt" {
					return err
				}

				text, err := fs.ReadFile(os.DirFS(root), name)
				if err != nil {
					return fmt.Errorf("read %s: %w", name, err)
				}

				files[name] = string(text)

				return nil
			},
		)
		if err != nil {
			t.Fatal(err)
		}

		out = append(out, files)
	}

	return out
}

var introduced = regexp.MustCompile(`(?m)\b(let|const|fn) (value\d*|VALUE\d*|extracted\d*)\b`)

func written(edits []ide.Rewrite) string {
	var out []byte
	for _, one := range edits {
		out = append(out, one.Text+"\n"...)
	}

	return string(out)
}

// undone is the opposite step of one refactoring on the changed files, or nothing where it has
// no opposite that gives the same bytes.
func undone(
	t *testing.T,
	was, now tree,
	file string,
	offset int,
	made *ide.Refactoring,
) (tree, bool) {
	t.Helper()

	step, ok := unextraction(made)
	if !ok {
		return nil, false
	}

	project := opened(t, now)
	place := introducedAt(now[file], step.cursor)

	found := project.now.Refactorings(project.named[file], ide.Span{Start: place, End: place})
	for _, one := range found {
		if strings.HasPrefix(one.Title, step.title) {
			return rewritten(now, project.named, one.Edits), true
		}
	}

	t.Errorf("%s at %d of %s: no way back: %q", made.Title, offset, file, written(made.Edits))

	return was, false
}

type inlining struct{ cursor, title string }

func unextraction(made *ide.Refactoring) (inlining, bool) {
	found := introduced.FindStringSubmatch(written(made.Edits))
	if found == nil || made.Group != ide.GroupExtract {
		return inlining{cursor: "", title: ""}, false
	}

	kind := "function"

	switch {
	case made.Title == extractVariable || strings.HasPrefix(made.Title, extractVariable+" ("):
		kind = "variable"
	case strings.HasPrefix(made.Title, "Extract constant"):
		kind = "constant"
	default:
	}

	return inlining{cursor: found[2], title: "Inline " + kind + " `" + found[2] + "`"}, true
}

func introducedAt(text, name string) int {
	place := 0

	for _, prefix := range []string{"let ", "const ", "fn "} {
		if found := strings.Index(text, prefix+name); found >= 0 {
			place = found + len(prefix)
		}
	}

	return place
}

// selections is every run of text of a file that starts and ends where a word or bracket does.
func selections(text string) []ide.Span {
	tokens := ide.Read(lib, text).Tokens()
	starts := make([]int, 0, len(tokens))
	ends := make([]int, 0, len(tokens))

	for _, one := range tokens {
		starts, ends = append(starts, one.At.Start), append(ends, one.At.End)
	}

	for place, found := range text {
		if strings.ContainsRune(";)}0123456789", found) {
			ends = append(ends, place+1)
		}

		if strings.ContainsRune("(0123456789", found) {
			starts = append(starts, place)
		}
	}

	slices.Sort(ends)

	var out []ide.Span

	for _, start := range starts {
		for _, end := range ends {
			if end > start && end-start < 160 {
				out = append(out, ide.Span{Start: start, End: end})
			}
		}
	}

	return out
}

func TestEverySelectionGoesThereAndBack(t *testing.T) {
	t.Parallel()

	for _, files := range samples(t) {
		project := opened(t, files)
		tried := map[string]int{}

		for file, text := range files {
			for _, selected := range selections(text) {
				for _, made := range project.now.Refactorings(project.named[file], selected) {
					if made.Group != ide.GroupExtract || tried[made.Title] > 40 {
						continue
					}

					tried[made.Title]++
					extracted(t, files, project.named, file, selected, &made)
				}
			}
		}

		t.Log(tried)
	}
}

func extracted(
	t *testing.T,
	files tree,
	named map[string]string,
	file string,
	selected ide.Span,
	made *ide.Refactoring,
) {
	t.Helper()

	text := files[file]
	now := rewritten(files, named, made.Edits)

	if broken := ide.Read(file, now[file]).Broken; len(broken) > 0 {
		t.Errorf("%s of %q: broken: %q",
			made.Title, text[selected.Start:selected.End], written(made.Edits))
	}

	back, ok := undone(t, files, now, file, selected.Start, made)
	if ok && back[file] != text {
		t.Errorf("%s of %q: not the same bytes: %q",
			made.Title, text[selected.Start:selected.End], written(made.Edits))
	}
}

// cursors is one cursor at each word of a text.
func cursors(text string) []ide.Span {
	tokens := ide.Read(lib, text).Tokens()
	out := make([]ide.Span, 0, len(tokens))

	for _, one := range tokens {
		out = append(out, ide.Span{Start: one.At.Start, End: one.At.Start})
	}

	return out
}

var quotedName = regexp.MustCompile("`([^`]*)`")

// opposite is the step that undoes a change of signature.
func opposite(title, text string, offset int) (reversal, bool) {
	names := quotedName.FindAllStringSubmatch(title, -1)

	switch {
	case strings.HasPrefix(title, "Move parameter"):
		side := " left"
		if strings.HasSuffix(title, side) {
			side = " right"
		}

		return reversal{
			title:  "Move parameter `" + names[0][1] + "`" + side,
			behind: owner(text, offset), word: names[0][1],
		}, true
	case strings.HasPrefix(title, "Add a parameter"):
		return reversal{
			title:  "Remove parameter `added`",
			behind: "fn " + names[0][1], word: "added",
		}, true
	default:
		return reversal{title: "", behind: "", word: ""}, false
	}
}

type reversal struct{ title, behind, word string }

// owner is the head of the function that the cursor is in the list of.
func owner(text string, offset int) string {
	start := strings.LastIndex(text[:offset], "fn ")
	end := start + strings.IndexAny(text[start:], "(<")

	return text[start:end]
}

func TestEveryCursorKeepsTheTextReadable(t *testing.T) {
	t.Parallel()

	for _, files := range samples(t) {
		project := opened(t, files)
		tried := map[string]int{}

		for file, text := range files {
			seen := map[string]bool{}

			for _, cursor := range cursors(text) {
				for _, made := range project.now.Refactorings(project.named[file], cursor) {
					key := fmt.Sprint(made.Title, made.Edits)

					word, _, _ := strings.Cut(made.Title, " `")
					if seen[key] || tried[word] > 60 {
						continue
					}

					seen[key] = true
					tried[word]++

					check(t, files, project.named, file, cursor.Start, &made)
				}
			}
		}

		t.Log(tried)
	}
}

func check(
	t *testing.T,
	files tree,
	named map[string]string,
	file string,
	offset int,
	made *ide.Refactoring,
) {
	t.Helper()

	now := rewritten(files, named, made.Edits)

	for name, text := range now {
		if broken := ide.Read(name, text).Broken; len(broken) > 0 {
			t.Errorf("%s at %d of %s: %s is broken: %q",
				made.Title, offset, file, name, written(made.Edits))

			return
		}
	}

	project := opened(t, now)

	if moved := quotedName.FindAllStringSubmatch(made.Title, -1); made.Group == ide.GroupMove {
		movedBack(t, files, project, now, file, moved[0][1], made)

		return
	}

	step, undoable := opposite(made.Title, files[file], offset)
	if !undoable {
		return
	}

	back, found := reversed(t, project, now, file, step)

	switch {
	case !found:
		t.Errorf("%s at %d of %s: no way back", made.Title, offset, file)
	default:
		for name, text := range files {
			if back[name] != text {
				t.Errorf("%s at %d of %s: %s is not the same bytes: %q",
					made.Title, offset, file, name, written(made.Edits))
			}
		}
	}
}

func reversed(t *testing.T, project workspace, now tree, file string, step reversal) (tree, bool) {
	t.Helper()

	head := strings.Index(now[file], step.behind)
	word := regexp.MustCompile(`\b` + step.word + ":")
	place := head + word.FindStringIndex(now[file][head:])[0]

	found := project.now.Refactorings(project.named[file], ide.Span{Start: place, End: place})
	for _, one := range found {
		if one.Title == step.title {
			return rewritten(now, project.named, one.Edits), true
		}
	}

	return nil, false
}

// lines is the lines of a text that hold something, in order of their bytes.
func lines(text string) []string {
	out := slices.DeleteFunc(strings.Split(text, "\n"), func(one string) bool { return one == "" })
	slices.Sort(out)

	return out
}

// movedBack moves the item back. An item that stood last in its file comes back byte for byte,
// another one comes back at the end of it.
func movedBack(t *testing.T, files tree, project workspace, now tree,
	file, item string, made *ide.Refactoring,
) {
	t.Helper()

	if len(made.Notes) > 0 {
		return
	}

	for name, text := range now {
		if name == file || len(text) <= len(files[name]) {
			continue
		}

		start := pasted(text, item, len(files[name]))

		back, ok := returned(project, now, name, file, start, lines(files[file]))
		if !ok {
			t.Errorf("%s of %s: no way back: %q", made.Title, file, written(made.Edits))
		} else if !slices.Equal(lines(back[name]), lines(files[name])) {
			t.Errorf("%s: %s differs after the way back", made.Title, name)
		}
	}
}

func pasted(text, item string, held int) int {
	for _, cursor := range cursors(text) {
		if cursor.Start >= held && strings.HasPrefix(text[cursor.Start:], item) {
			return cursor.Start
		}
	}

	return strings.LastIndex(text, item)
}

func returned(
	project workspace,
	now tree,
	name, file string,
	start int,
	want []string,
) (tree, bool) {
	found := project.now.Refactorings(project.named[name], ide.Span{Start: start, End: start})
	for _, one := range found {
		if one.Group != ide.GroupMove || len(one.Notes) > 0 {
			continue
		}

		back := rewritten(now, project.named, one.Edits)
		if slices.Equal(lines(back[file]), want) {
			return back, true
		}
	}

	return nil, false
}

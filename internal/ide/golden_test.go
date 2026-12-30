package ide_test

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/ide"
)

const nav = "../lsp/testdata/nav"

func TestEveryNameHasItsAnswer(t *testing.T) {
	t.Parallel()

	root, snapshot := open(t)
	lines := []string{}

	for _, name := range sources(t, root, snapshot) {
		full := filepath.Join(root, name)
		file := snapshot.File(full)

		for _, word := range snapshot.Words(full) {
			parts := []string{fmt.Sprintf("%s:%s %s ->", name, place(file, word.At.Start),
				file.Text[word.At.Start:word.At.End])}

			for index := range word.Found {
				found := &word.Found[index]
				there := snapshot.File(found.File)
				parts = append(parts, fmt.Sprintf(
					"%s:%s %s",
					relative(
						t,
						root,
						found.File,
					),
					place(there, found.Item.At.Start),
					sureness(found.Sure),
				))
			}

			if word.Why != "" {
				parts = append(parts, word.Why)
			}

			lines = append(lines, strings.Join(parts, " ")+"\n")
		}
	}

	compare(t, "names.golden", strings.Join(lines, ""))
}

func relative(t *testing.T, root, name string) string {
	t.Helper()

	out, err := filepath.Rel(root, name)
	if err != nil {
		t.Fatal(err)
	}

	return filepath.ToSlash(out)
}

func open(t *testing.T) (string, *ide.Snapshot) {
	t.Helper()

	root, err := filepath.Abs(filepath.Join(nav, "src"))
	if err != nil {
		t.Fatal(err)
	}

	snapshot, err := ide.Open(root).Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	return root, snapshot
}

// sources is every file the snapshot reads, below the root.
func sources(t *testing.T, root string, snapshot *ide.Snapshot) []string {
	t.Helper()

	var out []string

	err := fs.WalkDir(os.DirFS(root), ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && snapshot.File(filepath.Join(root, name)) != nil {
			out = append(out, name)
		}

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return out
}

// perKind is how many reference sets are kept for each kind.
const perKind = 20

func kindName(kind ide.Kind) string {
	return map[ide.Kind]string{
		ide.Func: "fn", ide.Struct: "struct", ide.Enum: "enum", ide.Variant: "variant", ide.Field: "field",
		ide.Trait: "trait", ide.Module: "module", ide.Const: "const", ide.Alias: "alias", ide.Macro: "macro",
		ide.Spec: "spec", ide.Lemma: "lemma", ide.Proof: "proof", ide.Param: "param", ide.Local: "local",
	}[kind]
}

func sureness(sure ide.Certainty) string {
	return map[ide.Certainty]string{ide.Exact: "exact", ide.Likely: "likely", ide.Unknown: "unknown"}[sure]
}

func TestReferencesOfEachKind(t *testing.T) {
	t.Parallel()

	root, snapshot := open(t)
	lines := []string{}
	taken := map[ide.Kind]int{}

	for _, name := range sources(t, root, snapshot) {
		full := filepath.Join(root, name)
		file := snapshot.File(full)

		for _, word := range snapshot.Words(full) {
			if !declares(snapshot, full, &word) || taken[word.Found[0].Item.Kind] >= perKind {
				continue
			}

			refs := snapshot.References(word.Found[0])
			if len(refs) == 0 {
				continue
			}

			kind := word.Found[0].Item.Kind
			taken[kind]++

			head := fmt.Sprintf("%s %s:%s %s ->",
				kindName(kind), name, place(file, word.At.Start), word.Found[0].Item.Name)
			lines = append(lines, head+refLine(t, root, snapshot, refs)+"\n")
		}
	}

	compare(t, "references.golden", strings.Join(lines, ""))
}

// declares says whether the word is the name in its own declaration.
func declares(snapshot *ide.Snapshot, full string, word *ide.Occurrence) bool {
	return len(word.Found) == 1 && word.Found[0].File == snapshot.Named(full) &&
		word.Found[0].Item.At == word.At
}

func refLine(t *testing.T, root string, snapshot *ide.Snapshot, refs []ide.Ref) string {
	t.Helper()

	out := ""

	for _, ref := range refs {
		parts := []string{
			relative(t, root, ref.File) + ":" + place(snapshot.File(ref.File), ref.At.Start),
		}

		if ref.Sure != ide.Exact {
			parts = append(parts, sureness(ref.Sure))
		}

		if ref.InContract {
			parts = append(parts, "contract")
		}

		if ref.InProof {
			parts = append(parts, "proof")
		}

		out = strings.Join(append([]string{out}, parts...), " ")
	}

	return out
}

func place(file *ide.File, offset int) string {
	before := file.Text[:offset]

	return fmt.Sprintf(
		"%d:%d",
		strings.Count(before, "\n")+1,
		offset-strings.LastIndexByte(before, '\n'),
	)
}

func compare(t *testing.T, name, got string) {
	t.Helper()

	path := filepath.Join(nav, name)
	if os.Getenv("UPDATE_GOLDEN") != "" {
		err := os.WriteFile(path, []byte(got), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		return
	}

	want, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}

	old := strings.Split(strings.ReplaceAll(string(want), "\r\n", "\n"), "\n")
	for index, line := range strings.Split(got, "\n") {
		if index >= len(old) || line != old[index] {
			t.Fatalf("%s line %d is now %q", name, index+1, line)
		}
	}

	if len(old) != len(strings.Split(got, "\n")) {
		t.Fatalf("%s lost lines", name)
	}
}

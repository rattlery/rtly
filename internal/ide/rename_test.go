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

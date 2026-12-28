package pack_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

const linkNote = " is a link in git but a text file here, so the archive holds only the " +
	"link's target path. Check out with core.symlinks=true, or replace it with a copy"

func trackedLink(t *testing.T, dir, name string) {
	t.Helper()

	blob, err := pack.Git(t.Context(), dir, "hash-object", "-w", "--", name)
	if err != nil {
		t.Fatal(err)
	}

	_, err = pack.Git(t.Context(), dir, "update-index", "--add", "--cacheinfo",
		"120000,"+strings.TrimSpace(string(blob))+","+name)
	if err != nil {
		t.Fatal(err)
	}
}

func TestNotesWarnOfALinkCheckedOutAsText(t *testing.T) {
	t.Parallel()

	dir := repo(t, map[string]string{rootBuild: rootLib, srcA: "b.rt", srcB: "b"})
	trackedLink(t, dir, srcA)

	_, err := pack.Git(t.Context(), dir, "add", srcB)
	if err != nil {
		t.Fatal(err)
	}

	notes := pack.Notes(dir)
	if len(notes) != 1 || notes[0] != srcA+linkNote {
		t.Errorf("notes %q", notes)
	}

	err = os.WriteFile(filepath.Join(dir, "src", "a.rt"), []byte("a copy\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	if notes = pack.Notes(dir); len(notes) != 0 {
		t.Errorf("notes of a copy %q", notes)
	}
}

func TestNotesNameManyTextLinksOnceBelowTheRepositoryRoot(t *testing.T) {
	t.Parallel()

	dir := repo(t, map[string]string{"pkg/BUILD": rootLib, "pkg/a": "c", "pkg/b": "c", "top": "c"})
	for _, name := range []string{"pkg/a", "pkg/b", "top"} {
		trackedLink(t, dir, name)
	}

	notes := pack.Notes(filepath.Join(dir, "pkg"))
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "links in git but text files here") ||
		!strings.HasSuffix(notes[0], "replace them with copies: a, b") {
		t.Errorf("notes %q", notes)
	}
}

func TestNotesSayNothingOfARealLink(t *testing.T) {
	t.Parallel()

	dir := repo(t, map[string]string{rootBuild: rootLib, "real.txt": "a"})
	link(t, "real.txt", filepath.Join(dir, "linked.txt"))

	_, err := pack.Git(t.Context(), dir, "-c", "core.symlinks=true", "add", ".")
	if err != nil {
		t.Fatal(err)
	}

	if notes := pack.Notes(dir); len(notes) != 0 {
		t.Errorf("notes %q", notes)
	}
}

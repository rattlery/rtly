package lsp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAnOpenBufferIsReadWhateverTheDiskHolds(t *testing.T) {
	t.Parallel()

	runs := []string{}
	made := goalsOf(t, Can{Trusted: false, Offline: true, Linux: false, Toolchain: false}, &runs)
	empty := filepath.Join(filepath.Dir(made.file), "empty.antt")
	unsaved := filepath.Join(filepath.Dir(made.file), "new.antt")

	err := os.WriteFile(empty, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	for _, file := range []string{empty, unsaved} {
		made.found.server.open[fileURI(file)] = Document{
			URI: fileURI(file), Path: file, Text: "gap n = ?here\n", Version: 1,
		}
	}

	page := unfinishedPage(t, made.found, made.uri)
	if rows := labelled(&page); rows != "gap unfinished empty.antt:1; gap unfinished new.antt:1" {
		t.Fatalf("%q %q", rows, page.Markdown)
	}
}

func TestWithoutAFolderNothingIsSaidToBeReadOrFinished(t *testing.T) {
	t.Parallel()

	child := Child{Program: ""} //nolint:exhaustruct_v5 // nothing is started
	found := newChecker(New("dev", child, func(dir string) string { return dir }))

	page := unfinishedPage(t, found, "")
	if page.Title != "Unfinished proofs" ||
		page.Markdown != "Nothing was read, since no project or folder is open." {
		t.Fatalf("%q %q", page.Title, page.Markdown)
	}
}

func TestTheSameFileInTwoFoldersGivesTwoRows(t *testing.T) {
	t.Parallel()

	child := Child{Program: ""} //nolint:exhaustruct_v5 // nothing is started
	server := New("dev", child, func(dir string) string { return dir })
	server.folders = []string{t.TempDir(), t.TempDir()}

	for _, folder := range server.folders {
		err := os.WriteFile(filepath.Join(folder, "a.antt"), []byte("gap n = ?here\n"), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	page := unfinishedPage(t, newChecker(server), "")
	if len(page.Nodes) != 2 || page.Nodes[0].ID == page.Nodes[1].ID {
		t.Fatalf("%+v", page.Nodes)
	}
}

func TestNestedFoldersListAFileOnceAndNoFetchedPackage(t *testing.T) {
	t.Parallel()

	child := Child{Program: ""} //nolint:exhaustruct_v5 // nothing is started
	server := New("dev", child, func(dir string) string { return dir })
	outer := t.TempDir()
	inner := filepath.Join(outer, "sub")
	server.folders = []string{outer, inner}
	fetched := filepath.Join(".rtly", "pkgs", "lib", "b.antt")

	for _, name := range []string{
		filepath.Join("sub", "a.antt"), fetched, filepath.Join("sub", fetched),
	} {
		file := filepath.Join(outer, name)

		err := os.MkdirAll(filepath.Dir(file), 0o700)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(file, []byte("gap n = ?here\n"), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		server.open[fileURI(file)] = Document{
			URI: fileURI(file), Path: file, Text: "gap n = ?here\n", Version: 1,
		}
	}

	page := unfinishedPage(t, newChecker(server), "")
	if rows := labelled(&page); rows != "gap unfinished sub/a.antt:1" {
		t.Fatalf("%q", rows)
	}
}

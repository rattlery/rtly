package swap

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

//nolint:paralleltest // replaces who owns a file
func TestAFileOfAnotherOwnerIsWrittenInPlace(t *testing.T) {
	dir := t.TempDir()
	path, link := filepath.Join(dir, "config"), filepath.Join(dir, "link")

	err := os.WriteFile(path, []byte("old"), 0o600)
	if err == nil {
		err = os.Link(path, link)
	}

	if err != nil {
		t.Fatal(err)
	}

	ownedByAnother = func(fs.FileInfo) bool { return true }

	t.Cleanup(func() { ownedByAnother = otherOwner })

	err = File(path, []byte("new"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(link) //nolint:gosec // a file of this test
	if err != nil || string(got) != "new" {
		t.Errorf("the file was replaced: %q %v", got, err)
	}
}

package swap

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheOldFileIsKeptUntilTheNewOneReadsBack(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	full := errors.New("the disk is full")

	err := os.WriteFile(path, []byte("old"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = guarded(
		path,
		[]byte("new"),
		func() error { return os.WriteFile(path, []byte("new"), 0o600) },
	)
	left, listErr := os.ReadDir(dir)

	if err != nil || listErr != nil || len(left) != 1 {
		t.Fatalf("after a good write: %v %v %v", err, listErr, left)
	}

	err = guarded(path, []byte("newer"), func() error {
		return errors.Join(os.WriteFile(path, []byte("ne"), 0o600), full)
	})

	copies, globErr := filepath.Glob(path + ".rtly-old-*")
	if globErr != nil || len(copies) != 1 {
		t.Fatalf("copies: %v %v", copies, globErr)
	}

	kept, readErr := os.ReadFile(copies[0])
	if readErr != nil || string(kept) != "new" ||
		!errors.Is(err, full) || !strings.Contains(err.Error(), copies[0]) {
		t.Errorf("kept %q: %v %v", kept, err, readErr)
	}
}

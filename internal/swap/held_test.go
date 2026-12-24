package swap_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/swap"
)

func TestAFileSomeoneReadsIsReplacedOnceTheyLetGo(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "rtly.toml")
	place(t, path, 0o600)

	second := filepath.Join(dir, "second")

	err := os.Link(path, second)
	if err != nil {
		t.Skip("no hard links here:", err)
	}

	reader, err := os.Open(path) //nolint:gosec // a test folder
	if err != nil {
		t.Fatal(err)
	}

	time.AfterFunc(100*time.Millisecond, func() {
		_ = reader.Close() //nolint:errcheck // a reader
	})

	err = swap.File(path, []byte(after), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	holds(t, path, after)
	holds(t, second, before)

	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 2 {
		t.Errorf("left behind: %v %v", left, err)
	}
}

func TestAFileHeldOpenIsWrittenInPlace(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "rtly.toml")
	place(t, path, 0o600)

	reader, err := os.Open(path) //nolint:gosec // a test folder
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = reader.Close() }() //nolint:errcheck // a reader

	err = swap.File(path, []byte(after), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	holds(t, path, after)
}

package graph_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
)

func twoLocks(t *testing.T, dir string) []lock.File {
	t.Helper()

	rows := make([]lock.File, 0, 2)

	for _, name := range []string{"one", "two"} {
		folder := filepath.Join(dir, ".rtly", "pkgs", "github.com", "acme", name, "1.0.0")

		err := os.MkdirAll(folder, 0o700)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(filepath.Join(folder, "rattlery.json"), []byte("{}"), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		rows = append(rows, lock.File{Packages: []lock.Package{{
			Name: "github.com/acme/" + name, Version: "1.0.0", SHA256: "sha256:00",
			Publisher: "", Index: 0, Direct: true,
		}}})
	}

	return rows
}

func TestPruneNeverEmptiesALockAnotherRunRewrites(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	rows := twoLocks(t, dir)

	err := lock.Write(dir, rows[0])
	if err != nil {
		t.Fatal(err)
	}

	var (
		other sync.WaitGroup
		done  = make(chan struct{})
	)

	other.Go(func() {
		for turn := 0; ; turn++ {
			select {
			case <-done:
				return
			default:
			}

			writeErr := lock.Write(dir, rows[turn%2])
			if errors.Is(writeErr, fs.ErrPermission) {
				continue
			}

			if writeErr != nil {
				t.Error(writeErr)

				return
			}

			time.Sleep(2 * time.Millisecond)
		}
	})

	defer other.Wait()
	defer close(done)

	for range 2000 {
		dropped, pruneErr := graph.Prune(dir)
		if pruneErr != nil || len(dropped) != 0 {
			t.Fatalf("dropped %v: %v", dropped, pruneErr)
		}
	}
}

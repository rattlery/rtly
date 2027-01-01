package fetch

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

const large = 300 << 20

func largeFile(t *testing.T, path string) {
	t.Helper()

	err := os.WriteFile(path, nil, 0o600)
	if err == nil {
		err = os.Truncate(path, large)
	}

	if err != nil {
		t.Fatal(err)
	}
}

//nolint:paralleltest // it counts the allocations of the whole program, so it runs alone
func TestAFolderWithABadNameIsNotReadIn(t *testing.T) {
	folder := t.TempDir()
	largeFile(t, filepath.Join(folder, "a-large-file"))
	largeFile(t, filepath.Join(folder, "no such name"))

	var before, after runtime.MemStats

	runtime.ReadMemStats(&before)

	same := SameSource(folder, nil)

	runtime.ReadMemStats(&after)

	if same {
		t.Fatal("a folder no archive holds is the same as one")
	}

	took := after.TotalAlloc - before.TotalAlloc
	if took > 1<<20 {
		t.Fatalf("%d bytes allocated", took)
	}
}

func TestReadingAheadStopsAtItsLimits(t *testing.T) {
	t.Parallel()

	folder := t.TempDir()
	for index := range 10 {
		name := filepath.Join(folder, strconv.Itoa(index))

		err := os.WriteFile(name, make([]byte, 1000), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	within := readUpTo(folder, 3500, 10)
	if len(within.held) != 3 {
		t.Errorf("%d files held in a budget for 3", len(within.held))
	}

	over := readUpTo(folder, 1<<20, 9)
	if len(over.held) != 0 || over.size != 0 {
		t.Errorf(
			"%d files and %d bytes of a folder with too many entries",
			len(over.held),
			over.size,
		)
	}
}

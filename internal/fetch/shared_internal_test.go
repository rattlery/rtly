package fetch

import (
	"path/filepath"
	"testing"
)

func TestSwapLeavesWhatAnotherRunWroteSinceTheRead(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "checkpoint")

	for _, step := range []struct {
		seen, data []byte
		done       bool
	}{
		{nil, []byte("12"), true},
		{nil, []byte("11"), false},
		{[]byte("12"), []byte("13"), true},
	} {
		done, err := saveIfSame(busyWait, path, step.seen, step.data)
		if err != nil || done != step.done {
			t.Fatalf("%s: %v %v", step.data, done, err)
		}
	}

	got, err := readShared(path)
	if err != nil || string(got) != "13" {
		t.Fatalf("%v %q", err, got)
	}
}

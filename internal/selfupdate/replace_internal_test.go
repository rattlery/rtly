package selfupdate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReplaceOnWindowsWorksWhileAnEarlierProgramCannotBeRemoved(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "rtly.exe")
	held := filepath.Join(path+".old", "running")

	err := os.MkdirAll(held, 0o700)
	if err != nil {
		t.Fatal(err)
	}

	for _, body := range []string{"old", "newer", "newest"} {
		if body == "old" {
			err = os.WriteFile(path, []byte(body), 0o600)
		} else {
			err = replace(path, []byte(body), goosWindows)
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	got, err := os.ReadFile(path) //nolint:gosec // a temp file
	left, globErr := filepath.Glob(path + ".old*")

	if err != nil || globErr != nil || string(got) != "newest" || len(left) != 2 {
		t.Fatalf("%v %v %q %v", err, globErr, got, left)
	}
}

package pack_test

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPackWalksAJunctionAsItsFolder(t *testing.T) {
	t.Parallel()

	dir := project(t)
	junction := filepath.Join(t.TempDir(), "j")

	//nolint:gosec // this test's own folders
	out, err := exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", junction, dir).
		CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}

	samePack(t, dir, junction)
}

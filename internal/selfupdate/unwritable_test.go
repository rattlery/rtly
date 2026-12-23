package selfupdate_test

import (
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/selfupdate"
)

func TestNoSelfUpdateWhereTheFolderCannotBeWritten(t *testing.T) {
	t.Parallel()

	gone := filepath.Join(t.TempDir(), "missing", "rtly")
	if got := selfupdate.UpdateCommand(gone); got != "" {
		t.Errorf("got %q", got)
	}
}

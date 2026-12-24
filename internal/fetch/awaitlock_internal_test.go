package fetch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestALockHeldForLongIsWaitedFor(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "checkpoint")

	err := os.WriteFile(path+".lock", nil, filePerm)
	if err != nil {
		t.Fatal(err)
	}

	time.AfterFunc(busyWait+time.Second, func() {
		_ = os.Remove(path + ".lock") //nolint:errcheck // the change below fails without it
	})

	err = Locked(path, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
}

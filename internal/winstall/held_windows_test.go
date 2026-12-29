package winstall_test

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func holdBriefly(t *testing.T, path string) {
	t.Helper()

	reader, err := os.Open(path) //nolint:gosec // a test folder
	if err != nil {
		t.Fatal(err)
	}

	time.AfterFunc(time.Second, func() {
		_ = reader.Close() //nolint:errcheck // a reader
	})
}

func TestInstallAndUninstallWaitForAProgramAScannerHolds(t *testing.T) {
	t.Parallel()

	here := newPlace(t)
	here.NoPath = true
	target := filepath.Join(here.Folder, running)

	err := here.Install(io.Discard, source(t, "one"), newest)
	if err != nil {
		t.Fatal(err)
	}

	holdBriefly(t, target)

	err = here.Install(io.Discard, source(t, "two"), newest)
	if err != nil {
		t.Fatal(err)
	}

	holdBriefly(t, target)

	err = here.Uninstall(io.Discard, target)
	if err != nil {
		t.Fatal(err)
	}

	_, err = os.Stat(target)
	if !os.IsNotExist(err) {
		t.Fatal("the program is still there:", err)
	}
}

package projlock_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/projlock"
	"golang.org/x/sys/windows"
)

func opened(t *testing.T, path string, access uint32) windows.Handle {
	t.Helper()

	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}

	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

	handle, err := windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}

	return handle
}

func deleting(t *testing.T, path string) func() {
	t.Helper()

	reader := opened(t, path, windows.GENERIC_READ)
	remover := opened(t, path, windows.DELETE)
	yes := []byte{1}

	err := windows.SetFileInformationByHandle(remover, windows.FileDispositionInfo, &yes[0], 1)
	if err != nil {
		t.Fatal(err)
	}

	err = windows.CloseHandle(remover)
	if err != nil {
		t.Fatal(err)
	}

	return func() {
		_ = windows.CloseHandle(reader) //nolint:errcheck // ends the delete
	}
}

func lockIn(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), ".rtly", "project.lock")

	err := os.Mkdir(filepath.Dir(path), 0o700)
	if err != nil {
		t.Fatal(err)
	}

	return path
}

func TestALockBeingDeletedIsWaitedFor(t *testing.T) {
	t.Parallel()

	for name, folder := range map[string]bool{"file": false, "folder": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			path := lockIn(t)
			going := filepath.Dir(path)

			if !folder {
				going = path

				err := os.WriteFile(path, nil, 0o600)
				if err != nil {
					t.Fatal(err)
				}
			}

			end := deleting(t, going)
			start := time.Now()

			time.AfterFunc(time.Second, end)

			release, err := projlock.Take(t.Context(), path, "rtly add", func(string) {})
			if err != nil {
				t.Fatal(err)
			}

			defer release()

			if took := time.Since(start); took < time.Second {
				t.Error("went on without the lock after", took)
			}

			short, stop := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer stop()

			_, err = projlock.Take(short, path, "rtly add", func(string) {})
			if err == nil {
				t.Error("two hold the lock")
			}
		})
	}
}

//nolint:paralleltest // shortens the package's waits
func TestADeleteThatNeverEndsBlocksNoOne(t *testing.T) {
	restore := projlock.SetPatience(300 * time.Millisecond)
	defer restore()

	path := lockIn(t)

	err := os.WriteFile(path, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	end := deleting(t, path)
	defer end()

	short, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()

	release, err := projlock.Take(short, path, "rtly add", func(string) {})
	if err != nil {
		t.Fatal(err)
	}

	release()
}

func TestAFolderThatBarsWritingIsNotWaitedFor(t *testing.T) {
	t.Parallel()

	path := lockIn(t)

	rule := []string{filepath.Dir(path), "/deny", "*S-1-1-0:(WD,AD)"}
	deny := exec.CommandContext(t.Context(), "icacls", rule...) //nolint:gosec // a test folder

	err := deny.Run()
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()

	release, err := projlock.Take(t.Context(), path, "rtly add", func(string) {})
	if err != nil {
		t.Fatal(err)
	}

	release()

	if took := time.Since(start); took > 3*time.Second {
		t.Error(took)
	}
}

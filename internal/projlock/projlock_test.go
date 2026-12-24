package projlock_test

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/projlock"
)

func TestTheSecondWaitsForTheFirst(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), ".rtly", "project.lock")

	first, err := projlock.Take(t.Context(), path, func() {})
	if err != nil {
		t.Fatal(err)
	}

	time.AfterFunc(1500*time.Millisecond, first)

	start, said := time.Now(), 0

	second, err := projlock.Take(t.Context(), path, func() { said++ })
	if err != nil {
		t.Fatal(err)
	}

	defer second()

	if said != 1 || time.Since(start) < time.Second {
		t.Error(said, time.Since(start))
	}
}

func TestAStoppedWaitEnds(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "project.lock")

	first, err := projlock.Take(t.Context(), path, func() {})
	if err != nil {
		t.Fatal(err)
	}

	defer first()

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	_, err = projlock.Take(ctx, path, func() {})
	if err == nil {
		t.Error("the held lock was taken")
	}
}

func TestAFolderThatTakesNoLockStillWorks(t *testing.T) {
	t.Parallel()

	blocked := filepath.Join(t.TempDir(), "file")

	err := os.WriteFile(blocked, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	release, err := projlock.Take(t.Context(), filepath.Join(blocked, "project.lock"), func() {})
	if err != nil {
		t.Fatal(err)
	}

	release()
}

func TestReleaseLeavesNothingBehind(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	release, err := projlock.Take(
		t.Context(),
		filepath.Join(dir, ".rtly", "project.lock"),
		func() {},
	)
	if err != nil {
		t.Fatal(err)
	}

	release()

	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 0 {
		t.Error(left, err)
	}
}

func TestOnlyOneHoldsItAtATime(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), ".rtly", "project.lock")

	var (
		group  sync.WaitGroup
		inside atomic.Int32
	)

	for range 8 {
		group.Go(func() {
			for range 10 {
				release, err := projlock.Take(t.Context(), path, func() {})
				if err != nil {
					t.Error(err)

					return
				}

				if inside.Add(1) != 1 {
					t.Error("two hold the lock")
				}

				time.Sleep(time.Millisecond)
				inside.Add(-1)
				release()
			}
		})
	}

	group.Wait()
}

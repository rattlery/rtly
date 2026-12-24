package projlock_test

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/projlock"
)

//nolint:paralleltest // shortens the package's waits
func TestAWaitNamesTheHolderAgainAndAgain(t *testing.T) {
	restore := projlock.SetWaits(200*time.Millisecond, 400*time.Millisecond)
	defer restore()

	path := filepath.Join(t.TempDir(), ".rtly", "project.lock")

	first, err := projlock.Take(t.Context(), path, "rtly add", func(string) {})
	if err != nil {
		t.Fatal(err)
	}

	time.AfterFunc(1500*time.Millisecond, first)

	var said []string

	second, err := projlock.Take(t.Context(), path, "rtly update", func(who string) {
		said = append(said, who)
	})
	if err != nil {
		t.Fatal(err)
	}

	defer second()

	want := fmt.Sprintf("rtly add (process %d)", os.Getpid())
	if len(said) < 2 || said[0] != want {
		t.Error(said)
	}
}

//nolint:gochecknoglobals // a test flag
var hold = flag.String("projlock.hold", "", "the lock a helper process holds")

func TestHoldsTheLockWhenAsked(t *testing.T) {
	t.Parallel()

	if *hold == "" {
		return
	}

	_, err := projlock.Take(t.Context(), *hold, "rtly add", func(string) {})
	if err != nil {
		t.Fatal(err)
	}

	_, _ = fmt.Println("held") //nolint:forbidigo // tells the parent

	time.Sleep(time.Minute)
}

func TestAKilledHolderLeavesNoLock(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), ".rtly", "project.lock")

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	helper := exec.CommandContext(t.Context(), self, //nolint:gosec // this test binary
		"-test.run=^TestHoldsTheLockWhenAsked$", "-projlock.hold="+path)

	out, err := helper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	err = helper.Start()
	if err != nil {
		t.Fatal(err)
	}

	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "held" {
		t.Fatal(line, err)
	}

	short, stop := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer stop()

	_, err = projlock.Take(short, path, "rtly add", func(string) {})
	if err == nil {
		t.Fatal("the helper does not hold the lock")
	}

	err = helper.Process.Kill()
	if err != nil {
		t.Fatal(err)
	}

	_ = helper.Wait() //nolint:errcheck // it was killed

	soon, done := context.WithTimeout(t.Context(), 10*time.Second)
	defer done()

	release, err := projlock.Take(soon, path, "rtly add", func(string) {})
	if err != nil {
		t.Fatal(err)
	}

	release()
}

func TestALinkedLockFileIsNeverWritten(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	kept := filepath.Join(dir, "kept")

	err := os.WriteFile(kept, []byte("mine"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(dir, "project.lock")
	if os.Symlink(kept, link) != nil {
		t.Skip("no links here")
	}

	release, err := projlock.Take(t.Context(), link, "rtly add", func(string) {})
	if err != nil {
		t.Fatal(err)
	}

	release()

	text, err := os.ReadFile(kept) //nolint:gosec // a test file
	if err != nil || string(text) != "mine" {
		t.Error(string(text), err)
	}
}

func TestAStoppedWaitEnds(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "project.lock")

	first, err := projlock.Take(t.Context(), path, "rtly add", func(string) {})
	if err != nil {
		t.Fatal(err)
	}

	defer first()

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	_, err = projlock.Take(ctx, path, "rtly add", func(string) {})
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

	release, err := projlock.Take(
		t.Context(),
		filepath.Join(blocked, "project.lock"),
		"rtly add",
		func(string) {},
	)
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
		"rtly add",
		func(string) {},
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
				release, err := projlock.Take(t.Context(), path, "rtly add", func(string) {})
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

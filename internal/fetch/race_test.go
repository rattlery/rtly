package fetch_test

import (
	"context"
	"sync"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

func TestTwoAddsAtOnceNeverLeaveAnEmptyLock(t *testing.T) {
	t.Parallel()

	hub := newHub(t)
	hub.AddPackage(t, "acme", "other", map[string][]byte{v100: fetchtest.Tar(t)})

	for range 200 {
		dir := t.TempDir()

		var runs sync.WaitGroup

		for _, spec := range []string{acmeLib, "github.com/acme/other"} {
			runs.Go(func() {
				_, err := hub.Client().AddTree(context.Background(), dir, spec, true)
				if err != nil {
					t.Error(err)
				}
			})
		}

		runs.Wait()

		file, err := lock.Read(dir)
		if err != nil || len(file.Packages) == 0 {
			t.Fatalf("lock %+v %v", file, err)
		}
	}
}

func TestTwoInstallsOfOnePackageBothSucceed(t *testing.T) {
	t.Parallel()

	hub := newHub(t)
	first := t.TempDir()

	_, err := hub.Client().Add(context.Background(), first, acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	file, err := lock.Read(first)
	if err != nil {
		t.Fatal(err)
	}

	for range 50 {
		dir := t.TempDir()

		var runs sync.WaitGroup

		for range 4 {
			runs.Go(func() {
				err := hub.Client().InstallLocked(context.Background(), dir, file)
				if err != nil {
					t.Error(err)
				}
			})
		}

		runs.Wait()

		if t.Failed() {
			return
		}
	}
}

package fetch_test

import (
	"context"
	"sync"
	"testing"
)

func TestTwoRunsInOneProjectBothSucceed(t *testing.T) {
	t.Parallel()

	hub := newHub(t)
	dir := t.TempDir()

	_, err := hub.Client().Add(context.Background(), dir, acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	var runs sync.WaitGroup

	for range 2 {
		runs.Go(func() {
			for range 50 {
				_, err := hub.Client().Info(context.Background(), dir, acmeLib)
				if err != nil {
					t.Error(err)

					return
				}
			}
		})
	}

	runs.Wait()
}

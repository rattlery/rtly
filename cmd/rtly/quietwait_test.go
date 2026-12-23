package main

import (
	"context"
	"io"
	"testing"
)

func TestQuietHearsNoWaitingLines(t *testing.T) {
	t.Parallel()

	ctx := context.WithValue(context.Background(), quietKey{}, true)
	if notingClient(ctx, io.Discard).Note != nil {
		t.Error("--quiet still notes a wait")
	}

	if notingClient(context.Background(), io.Discard).Note == nil {
		t.Error("no note without --quiet")
	}
}

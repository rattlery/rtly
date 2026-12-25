package main

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/projlock"
)

const bellPatience = 3 * time.Minute

type lockBell struct {
	ring func()
	text bytes.Buffer
}

func (b *lockBell) Write(text []byte) (int, error) {
	if bytes.Contains(text, []byte("waiting for rtly add (process ")) {
		b.ring()
	}

	return b.text.Write(text) //nolint:wrapcheck // never fails
}

func (b *lockBell) String() string { return b.text.String() }

// waitsForLock holds the project lock at path until the command says that it waits.
func waitsForLock(t *testing.T, path string, command func(ctx context.Context, errOut *lockBell)) {
	t.Helper()

	release, err := projlock.Take(t.Context(), path, "rtly add", func(string) {})
	if err != nil {
		t.Fatal(err)
	}

	bell := &lockBell{ring: sync.OnceFunc(release), text: bytes.Buffer{}}
	defer bell.ring()

	ctx, cancel := context.WithTimeout(t.Context(), bellPatience)
	defer cancel()

	command(ctx, bell)

	if !strings.Contains(bell.String(), "waiting for rtly add (process ") {
		t.Error("never said that it waits:", bell.String())
	}
}

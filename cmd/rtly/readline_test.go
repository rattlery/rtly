package main

import (
	"errors"
	"io"
	"testing"
)

type stalled struct{ reads int }

func (s *stalled) Read([]byte) (int, error) {
	s.reads++
	if s.reads > 1000 {
		return 0, io.EOF
	}

	return 0, nil
}

func TestReadLineGivesUpOnAReaderThatSendsNothing(t *testing.T) {
	t.Parallel()

	_, err := readLine(&stalled{reads: 0})
	if !errors.Is(err, io.ErrNoProgress) {
		t.Fatal(err)
	}
}

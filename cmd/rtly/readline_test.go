package main

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/rattlery/rtly/internal/pack"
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

func cutOff(said string) io.Reader {
	return io.MultiReader(strings.NewReader(said), &stalled{reads: 0})
}

func TestAPublishQuestionTakesNoYesFromAStalledLine(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	deps := testEnv(&buf)
	deps.stdout = &buf

	deps.stdin = cutOff("y")

	err := confirm(deps.stdin, &buf, new(pack.Result), "")
	if !errors.Is(err, errAborted) {
		t.Error("one package:", err)
	}

	deps.stdin = cutOff("y")

	err = confirmAll(deps, nil)
	if !errors.Is(err, errAborted) {
		t.Error("all packages:", err)
	}

	deps.stdin = strings.NewReader("y")

	err = confirmAll(deps, nil)
	if err != nil {
		t.Error("input that ends after y:", err)
	}
}

//nolint:paralleltest // t.Chdir
func TestTheSecondPublishQuestionStopsOnAStalledInput(t *testing.T) {
	allRepo(t, &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	})

	packed, err := pack.Pack(loneDir)
	if err != nil {
		t.Fatal(err)
	}

	put(t, filepath.Join(loneDir, "README.md"), "Edited.\n")

	for _, said := range []string{"", "y"} {
		var buf bytes.Buffer

		deps := testEnv(&buf)
		deps.stdout, deps.stdin = &buf, cutOff(said)

		err = sayChanged(deps, &publishOpts{
			bundle: nil, dir: loneDir, confirm: "", yes: false, inCI: false, dryRun: false,
		}, &packed)
		if !errors.Is(err, errAborted) {
			t.Errorf("%q: %v", said, err)
		}
	}

	deps := testEnv(new(bytes.Buffer))
	deps.stdin = iotest.ErrReader(io.ErrUnexpectedEOF)

	err = sayChanged(deps, &publishOpts{
		bundle: nil, dir: loneDir, confirm: "", yes: false, inCI: false, dryRun: false,
	}, &packed)
	if !errors.Is(err, errAborted) {
		t.Error("input that fails:", err)
	}
}

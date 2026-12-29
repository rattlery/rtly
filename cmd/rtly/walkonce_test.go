package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublishSeesWhatChangedAfterItListed(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	}
	allRepo(t, fake)

	late := &onRead{
		do: func() {
			put(t, filepath.Join(loneDir, "BUILD.bazel"),
				"rattle_library(name = \"late\", srcs = [\"gone.rt\"])\n")
		},
		from: strings.NewReader("y\n"),
	}

	var buf bytes.Buffer

	code := publishAsLinux(t.Context(), late, &buf, &buf, loneDir)
	// Only a walk taken after the answer holds the BUILD file, and so reaches this blocker.
	if code == exitOK || fake.sent != 0 || !strings.Contains(buf.String(), "local_path_override") {
		t.Fatal(code, fake.sent, buf.String())
	}
}

// Each walk of a package folder starts git, so this keeps the walks from creeping back.
const publishGitStarts = 6

func TestPlainPublishStartsGitSeldom(t *testing.T) {
	fake := &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	}
	allRepo(t, fake)

	// Ignored files cost one more start for each walk, so the count is of a checkout without any.
	err := os.RemoveAll(filepath.Join(loneDir, ".rtly"))
	if err != nil {
		t.Fatal(err)
	}

	trace := filepath.Join(t.TempDir(), "trace")
	t.Setenv("GIT_TRACE2_EVENT", trace)

	code, out := publishHere(t, flagYes, loneDir)
	if code != exitOK || fake.sent != 1 {
		t.Fatal(code, fake.sent, out)
	}

	raw, err := os.ReadFile(trace) //nolint:gosec // this test's own file
	if err != nil {
		t.Fatal(err)
	}

	if starts := strings.Count(string(raw), `"event":"start"`); starts > publishGitStarts {
		t.Fatalf("a plain publish started git %d times, more than %d", starts, publishGitStarts)
	}
}

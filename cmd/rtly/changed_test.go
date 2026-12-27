package main

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

const changedWarning = "Warning: the files changed after they were packed: README.md. This upload " +
	"holds them as they were before, so run rtly publish again to pack them as they are now."

func TestPublishSaysSourcesChangedAfterPacking(t *testing.T) { //nolint:paralleltest // t.Chdir
	for second, sent := range map[string]int{"": 1, "y\n": 1, "n\n": 0} {
		fake := &allHub{
			sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
			status: 0, lists: "",
		}
		allRepo(t, fake)

		late := &onRead{
			do:   func() { put(t, filepath.Join(loneDir, "README.md"), "Edited.\n") },
			from: io.MultiReader(strings.NewReader("y\n"), strings.NewReader(second)),
		}

		var buf bytes.Buffer

		publishAsLinux(t.Context(), late, &buf, &buf, loneDir)
		said(t, buf.String(), changedWarning, "Publish the files as they were packed? [y/N]")

		if fake.sent != sent {
			t.Errorf("%q: sent %d\n%s", second, fake.sent, buf.String())
		}
	}
}

func TestPublishWithYesOnlyWarnsOfChangedSources(t *testing.T) { //nolint:paralleltest // t.Chdir
	allRepo(t, &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	})

	packed, err := pack.Pack(loneDir)
	if err != nil {
		t.Fatal(err)
	}

	put(t, filepath.Join(loneDir, "README.md"), "Edited.\n")

	var buf bytes.Buffer

	deps := testEnv(&buf)
	deps.stdout = &buf

	err = sayChanged(deps, &publishOpts{
		bundle: nil, dir: loneDir, confirm: "", yes: true, inCI: false, dryRun: false,
	}, &packed)
	if err != nil || buf.String() != changedWarning+"\n" {
		t.Errorf("%v %q", err, buf.String())
	}
}

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
	"github.com/rattlery/rtly/internal/projlock"
)

//nolint:paralleltest // t.Chdir and a hub
func TestTheCommandsOfEditorsAreOnesRtlyTakes(t *testing.T) {
	twoVersions(t)

	named := &lsp.CommandArgs{
		Folder: "", Query: "semver", Packages: []string{libName}, Limit: 5,
		Dev: false, DryRun: false, Latest: true,
	}

	for _, name := range []string{
		lsp.CommandAdd, lsp.CommandSearch, lsp.CommandSearchContracts, lsp.CommandUpdate,
		lsp.CommandAudit, lsp.CommandFetch, lsp.CommandVerify, lsp.CommandRemove,
	} {
		run, err := lsp.CommandLine(name, named)
		if err != nil {
			t.Fatal(name, err)
		}

		code, out, errText := runCLI(t, slices.Insert(run.Line, 1, flagJSON)...)
		if code == exitUsage {
			t.Error(name, run.Line, out, errText)
		}

		replyOf(t, out)
	}
}

func TestTheCommandsThatWriteAreTheOnesThatTakeTheLock(
	t *testing.T,
) {
	t.Chdir(t.TempDir())
	writeFile(t, "rtly.toml", "")

	for _, name := range []string{
		lsp.CommandSearch, lsp.CommandSearchContracts, lsp.CommandAdd, lsp.CommandRemove,
		lsp.CommandUpdate, lsp.CommandAudit, lsp.CommandFetch, lsp.CommandVerify,
	} {
		for _, dry := range []bool{false, true} {
			run, err := lsp.CommandLine(name, &lsp.CommandArgs{
				Folder: "", Query: "x", Packages: []string{libName}, Limit: 0,
				Dev: false, DryRun: dry, Latest: false,
			})
			if err != nil {
				t.Fatal(name, err)
			}

			if changesProject(run.Line) != run.Writes {
				t.Error(name, run.Line, "written as a write:", run.Writes)
			}
		}
	}
}

func TestASearchForWhatLooksLikeAFlagSearchesForIt(t *testing.T) { //nolint:paralleltest // a hub
	twoVersions(t)

	for _, query := range []string{"--offline", "-h", "--functions", flagJSON, "--witness-key=x"} {
		request, err := searchQuery([]string{"--limit", "3", flagJSON, dashes, query})
		if err != nil || request.query != query || request.functions || !request.asJSON {
			t.Error(query, request, err)
		}

		code, out, errText := runCLI(t, cmdSearch, flagJSON, dashes, query)
		if code == exitUsage || code == exitOK && !strings.HasPrefix(out, "{") {
			t.Error(query, code, out, errText)
		}
	}
}

func TestAWriteGivenUpWhileWaitingChangesNothing(t *testing.T) {
	twoVersions(t)
	writeFile(t, "rtly.toml", "")

	err := os.MkdirAll(filepath.Dir(projectLockPath), 0o700)
	if err != nil {
		t.Fatal(err)
	}

	release, err := projlock.Take(t.Context(), projectLockPath, "rtly add", func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	// The empty stdin is a server that has closed it.
	t.Setenv("RTLY_CANCEL_ON_STDIN_CLOSE", "1")

	var out, said bytes.Buffer

	code := run(
		context.Background(),
		[]string{cmdAdd, libName, flagJSON},
		strings.NewReader(""),
		&out,
		&said,
	)

	written, err := os.ReadFile("rtly.toml")
	if err != nil || len(written) != 0 || code == exitOK ||
		!strings.Contains(out.String(), lsp.ErrStoppedWaiting.Error()) {
		t.Error(code, out.String(), said.String(), string(written), err)
	}
}

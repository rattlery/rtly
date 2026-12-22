package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/lock"
)

func TestOutdatedListsNewerVersionsWithTheirVerdict(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, out, _ := updateFixture(t, 200*time.Hour, assumedClaims)
	client.Cooldown = 72 * time.Hour

	got, err := loadGraph()
	if err != nil {
		t.Fatal(err)
	}

	row, found, err := outdatedRowFor(
		context.Background(),
		env{
			stdin:      nil,
			stdout:     out,
			errlog:     nil,
			client:     nil,
			canPublish: false,
			progress:   nil,
			reply:      nil,
		},
		client,
		&got,
		got.Nodes[libName],
	)
	if err != nil || !found {
		t.Fatalf("%v %v", found, err)
	}

	text := formatOutdated([]outdatedRow{row})
	for _, want := range []string{"Package", libName, ver100, "1.1.0", "direct", "weakens a contract (1 changes)"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %q", want, text)
		}
	}
}

func TestOutdatedShowsAHeldVersion(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, out, _ := updateFixture(t, 2*time.Hour, provedClaims)
	client.Cooldown = 72 * time.Hour

	got, err := loadGraph()
	if err != nil {
		t.Fatal(err)
	}

	row, found, err := outdatedRowFor(
		context.Background(),
		env{
			stdin:      nil,
			stdout:     out,
			errlog:     nil,
			client:     nil,
			canPublish: false,
			progress:   nil,
			reply:      nil,
		},
		client,
		&got,
		got.Nodes[libName],
	)
	if err != nil || found && row.latest == "" {
		t.Fatalf("%+v %v %v", row, found, err)
	}
}

func TestUpdateDryRunChangesNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, out, pkg := updateFixture(t, 200*time.Hour, assumedClaims)

	err := updateAll(
		context.Background(),
		env{
			stdin:      nil,
			stdout:     out,
			errlog:     nil,
			client:     nil,
			canPublish: false,
			progress:   nil,
			reply:      nil,
		},
		client,
		[]lock.Package{pkg},
		previewUpdate,
	)

	file, readErr := lock.Read(".")
	if err != nil || readErr != nil || file.Packages[0].Version != ver100 ||
		!strings.Contains(out.String(), "Would update acme/lib 1.0.0 to 1.1.0") ||
		!strings.Contains(out.String(), "Dry run: nothing was changed.") ||
		!strings.Contains(out.String(), "weakens a contract") {
		t.Fatalf("%v %v %q", err, readErr, out.String())
	}
}

func TestTreeAndWhyRunOffline(t *testing.T) { //nolint:paralleltest // t.Chdir
	updateFixture(t, 200*time.Hour, provedClaims)

	code, out, _ := runCLI(t, cmdTree)
	if code != exitOK || !strings.Contains(out, "acme/lib 1.0.0") {
		t.Fatalf("%d %q", code, out)
	}

	code, out, _ = runCLI(t, cmdWhy, libName)
	if code != exitOK || !strings.Contains(out, "direct dependency") {
		t.Fatalf("%d %q", code, out)
	}

	code, _, errText := runCLI(t, cmdWhy, "acme/none")
	if code != exitUsage || !strings.Contains(errText, "is not in rtly.lock") {
		t.Fatalf("%d %q", code, errText)
	}
}

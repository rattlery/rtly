package main

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJobSummaryEndsWithTheReadmeBadges(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "summary")
	deps := env{
		stdin: nil, stdout: io.Discard, errlog: log.New(io.Discard, "", 0), progress: nil,
		client: nil, canPublish: false,
	}
	warnings := []string{"take is used twice"}
	writeJobSummary(
		deps,
		path,
		"github.com/acme/widgets",
		ver100,
		"",
		nil,
		warnings,
		summaryPublished,
	)

	written, err := os.ReadFile(path) //nolint:gosec // a temp file
	if err != nil {
		t.Fatal(err)
	}

	const (
		badge = "https://rattlery.dev/badge/github.com/acme/widgets"
		page  = "https://rattlery.dev/packages/github.com/acme/widgets"
		want  = "\n- Warning: take is used twice\n\nBadges for your README:\n\n```markdown\n" +
			"[![Rattlery](" + badge + "/tier.svg)](" + page + ") " +
			"[![Re-checked](" + badge + "/rechecked.svg)](" + page + ")\n```\n"
	)

	if !strings.HasSuffix(string(written), want) {
		t.Errorf("got %q", written)
	}
}

package main

import (
	"context"
	"io"
	"log"
	"strings"
	"testing"
)

func TestPublishRefusesAWrongConfirmBeforeAsking(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, "rattlery.json", manifestText(t, "github.com/acme/app", "2.0.0"))
	put(t, "README.md", "# A library\n")

	var out strings.Builder

	deps := env{
		stdin: strings.NewReader(""), stdout: &out, errlog: log.New(io.Discard, "", 0),
		progress: nil, client: nil, canPublish: false,
	}
	opts := &publishOpts{
		dir: ".", confirm: "github.com/acme/app@1.0.0", bundle: nil,
		yes: false, inCI: false, dryRun: false,
	}

	_, err := prepare(context.Background(), deps, opts)
	if err == nil || !strings.Contains(err.Error(), "nothing was uploaded") {
		t.Fatal(err)
	}

	if strings.Contains(out.String(), "[y/N]") {
		t.Errorf("asked first: %s", out.String())
	}
}

package main

import (
	"context"
	"strings"
	"testing"
)

func TestUploadRefusesWhatWasNotConfirmed(t *testing.T) {
	t.Parallel()

	var (
		deps env
		rel  release
	)

	rel.name, rel.version, rel.confirmed = pkgAB, "2.0.0", pkgAB+"@1.0.0"

	err := upload(context.Background(), deps, &rel)
	if err == nil || !strings.Contains(err.Error(), "nothing was uploaded") {
		t.Fatal(err)
	}
}

func TestAJSONReplyKeepsItsWarnings(t *testing.T) {
	t.Parallel()

	got := withWarnings(
		[]byte(`{"name":"a","warnings":["said twice"]}`),
		"uploading\nWarning: said twice.\nwarning: from the hub\n",
	)

	want := `{"name":"a","warnings":["said twice","from the hub"]}`
	if got != want {
		t.Errorf("got %s", got)
	}

	if got := withWarnings([]byte("{}\n"), "building\n"); got != "{}\n" {
		t.Errorf("got %q", got)
	}
}

package verify_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/verify"
)

func TestAllNotesALegacyOwnerSignatureOnce(t *testing.T) {
	t.Parallel()

	hub := fetchtest.NewLegacySigned(t, "acme", "lib", map[string][]byte{"1.0.0": fetchtest.Tar(t)})
	dir := t.TempDir()

	_, err := hub.Client().Add(context.Background(), dir, "github.com/acme/lib")
	if err != nil {
		t.Fatal(err)
	}

	var notes bytes.Buffer

	client := hub.Client()
	client.Notes = &notes

	err = verify.AllWith(context.Background(), client, dir)
	if err != nil {
		t.Fatal(err)
	}

	if strings.Count(notes.String(), "does not cover its claims") != 1 {
		t.Errorf("notes %q", notes.String())
	}
}

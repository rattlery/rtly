package fetch_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestAddNotesALegacyOwnerSignatureOnce(t *testing.T) {
	t.Parallel()

	hub := fetchtest.NewLegacySigned(t, "acme", "lib", map[string][]byte{v100: fetchtest.Tar(t)})

	var notes bytes.Buffer

	client := hub.Client()
	client.Notes = &notes

	_, err := client.Add(context.Background(), t.TempDir(), "github.com/acme/lib")
	if err != nil {
		t.Fatal(err)
	}

	if strings.Count(notes.String(), "does not cover its claims") != 1 {
		t.Errorf("notes %q", notes.String())
	}
}

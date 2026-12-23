package fetch_test

import (
	"context"
	"os"
	"testing"
)

func TestInfoShowsTierAndPublisherWithoutInstalling(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "", `{"github":"someone"}`)
	dir := t.TempDir()

	res, err := hub.Client().Info(context.Background(), dir, acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	if res.Version != v100 || res.Tier == "" || res.Publisher != "github:someone" {
		t.Fatalf("unexpected info %+v, publisher %q", res, res.Publisher)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 0 {
		t.Fatalf("info wrote %v", entries)
	}
}

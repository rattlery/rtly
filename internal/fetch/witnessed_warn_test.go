package fetch_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAWitnessedCheckpointThatCannotBeSavedOnlyWarns(t *testing.T) {
	wit := newWitness(t, "w.test/one")
	t.Setenv("RTLY_WITNESS_KEYS", wit.vkey())

	dir := t.TempDir()

	err := os.MkdirAll(filepath.Join(dir, ".rtly", "witnessed", "in the way"), 0o700)
	if err != nil {
		t.Fatal(err)
	}

	hub := newHub(t)
	hub.Mutate = cosign(wit)

	var warnings bytes.Buffer

	client := hub.Client()
	client.Warnings = &warnings

	err = add(t, client, dir)
	if err != nil || !strings.Contains(warnings.String(), "witnessed checkpoint") {
		t.Fatalf("%v %q", err, warnings.String())
	}
}

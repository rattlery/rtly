package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/rtly/internal/root"
)

func TestV2SpecSetsTheWitnessQuorum(t *testing.T) {
	t.Parallel()

	_, err := build("v2.spec.json", "", "", "", "")
	if err == nil || strings.Contains(err.Error(), "parse spec") ||
		strings.Contains(err.Error(), "read spec") {
		t.Fatalf("got %v", err)
	}
}

func TestReleaseKeysAreTheRootKeys(t *testing.T) {
	t.Parallel()

	var file root.File

	_, signer, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	file.Root.Keys = []hybrid.PublicKey{signer.Public()}
	withRelease(&file)

	if len(file.Release.Keys) != 1 || file.Release.Keys[0].ID() != signer.Public().ID() {
		t.Fatalf("got %+v", file.Release)
	}
}

func TestSpecWithAnUnknownFieldIsRefused(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	spec := filepath.Join(dir, "spec.json")

	err := os.WriteFile(
		spec,
		[]byte(`{"version":1,"origin":"rattlery.dev/log","extra":[]}`),
		0o600,
	)
	if err != nil {
		t.Fatal(err)
	}

	_, err = build(spec, "", "", "", "")
	if err == nil || !strings.Contains(err.Error(), "parse spec") {
		t.Fatalf("got %v", err)
	}
}

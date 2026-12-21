package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSpecWithAnUnknownFieldIsRefused(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	spec := filepath.Join(dir, "spec.json")

	err := os.WriteFile(
		spec,
		[]byte(`{"version":1,"origin":"rattlery.dev/log","sorces":[]}`),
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

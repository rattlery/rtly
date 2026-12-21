package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestToolchainScopeFollowsTheProject(t *testing.T) {
	t.Parallel()

	root := filepath.Join(t.TempDir(), "rattle")
	project := t.TempDir()
	inner := filepath.Join(project, "a", "b")

	err := os.MkdirAll(inner, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(project, "rattlery.json"), []byte("{}"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	got, err := toolchainScope(inner, root)
	if err != nil || got != project {
		t.Fatalf("inside a project: %q %v", got, err)
	}

	got, err = toolchainScope(t.TempDir(), root)
	if err != nil || got != root {
		t.Fatalf("outside a project: %q %v", got, err)
	}
}

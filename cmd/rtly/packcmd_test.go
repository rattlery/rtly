package main

import "testing"

func TestPackTakesEveryFlagIncludingDate(t *testing.T) {
	t.Parallel()

	args := []string{
		"--out", "o", "--name", "own/pkg", "--version", ver100, "--description", "d",
		"--license", "GPL-3.0-only", "--toolchain", "sha256:x", "--date", "2026-12-21", "dir",
	}

	if limit := commands()[cmdPack].maxArgs; len(args) > limit {
		t.Errorf("pack takes %d arguments, a full call has %d", limit, len(args))
	}

	got := parsePack(args)
	if !got.completed || got.date != "2026-12-21" || got.dir != "dir" {
		t.Errorf("got %+v", got)
	}
}

package main

import (
	"slices"
	"strings"
	"testing"
)

const (
	flagOut = "--out"
	argDir  = "dir"
	argCli  = "cli"
)

func TestPackTakesEveryFlagIncludingDate(t *testing.T) {
	t.Parallel()

	args := []string{
		flagOut, "o", flagName, "own/pkg", flagVersion, ver100, "--description", "d",
		"--license", "GPL-3.0-only", "--toolchain", "sha256:x", "--date", "2026-12-21",
		"--keywords", "a,b", "--package", argCli, flagPrebuilt, argDir,
	}

	if limit := commands()[cmdPack].maxArgs; len(args) > limit {
		t.Errorf("pack takes %d arguments, a full call has %d", limit, len(args))
	}

	got := parsePack(args)
	if !got.completed || got.date != "2026-12-21" || got.dir != argDir {
		t.Errorf("got %+v", got)
	}
}

func fullPack() []string {
	return strings.Fields(
		"--out o --name own/pkg --version 1.0.0 --description d --license MIT --toolchain sha256:x",
	)
}

func TestPackTakesPrebuilt(t *testing.T) {
	t.Parallel()

	args := slices.Concat(fullPack(), []string{flagPrebuilt, argDir})

	got := parsePack(args)
	if !got.completed || !got.opts.Prebuilt || got.dir != argDir {
		t.Errorf("got %+v", got)
	}

	if parsePack(fullPack()).opts.Prebuilt {
		t.Error("prebuilt without the flag")
	}
}

func TestPackTakesAPackageFolder(t *testing.T) {
	t.Parallel()

	got := parsePack([]string{
		flagOut, "o", flagName, "own/pkg", flagVersion, ver100, "--description", "d",
		"--license", "MIT", "--toolchain", "sha256:x", "--package", argCli, argDir,
	})
	if !got.completed || got.folder != argCli || got.dir != argDir {
		t.Errorf("got %+v", got)
	}
}

func TestPackListsTheCommandForEachCandidate(t *testing.T) {
	t.Parallel()

	got := rerun([]string{flagOut, "o", argDir}, []string{argCli, "tokenizer"})
	want := "  rtly pack --out o dir --package cli\n  rtly pack --out o dir --package tokenizer"

	if got != want {
		t.Errorf("got %q", got)
	}
}

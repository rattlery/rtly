package main

import (
	"context"
	"strings"
	"testing"
)

func TestHelpCacheNamesWhatCleanCovers(t *testing.T) { //nolint:paralleltest // runs the CLI
	said := mustRun(t, cmdHelp, cmdCache)

	cover := "info and clean cover the download cache, the programs rtly run built, the Bazel cache"
	if strings.Contains(said, "Both ") || !strings.Contains(said, cover) ||
		!strings.Contains(said, "In the download cache clean removes only the files rtly wrote.") {
		t.Fatal(said)
	}
}

func TestHelpTrustSaysWhatPinnedIs(t *testing.T) { //nolint:paralleltest // runs the CLI
	said := mustRun(t, cmdHelp, topicTrust)
	if !strings.Contains(said, "pinned (rtly.lock already names this exact archive)") {
		t.Fatal(said)
	}
}

func TestHelpToolchainGivesParagraphs(t *testing.T) { //nolint:paralleltest // runs the CLI
	said := mustRun(t, cmdHelp, cmdToolchain)
	for _, start := range []string{
		"\n\nBefore the first such download", "\n\n--bazelrc <file>", "\n\nstd, in a Bazel project",
		"\n\npin writes", "\n\ncompare hashes",
	} {
		if !strings.Contains(said, start) {
			t.Error(start, said)
		}
	}
}

func TestBuildOfALibraryOnAnotherSystemIsInLines(t *testing.T) {
	t.Chdir(t.TempDir())

	err := checkLocalHost(context.WithValue(context.Background(), machineKey{},
		machine{goos: osWindows, goarch: goarchAMD64, cpuinfo: "", meminfo: ""}), ".")
	if err == nil {
		t.Fatal("windows can build")
	}

	lines := strings.Split(err.Error(), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[1], "rtly new <name> --bin") ||
		!strings.HasPrefix(lines[3], "Rattle builds only") {
		t.Fatal(err)
	}
}

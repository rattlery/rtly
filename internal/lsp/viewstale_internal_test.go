package lsp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/goals"
)

func TestMarksTurnGreyWhenWhatBuildsTheSourceChanges(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		"rtly.lock", "rtly.toml", "MODULE.bazel", "BUILD.bazel", "rules.bzl", ".bazelversion",
		".rtly/override.bazelrc",
	} {
		runs := []string{}
		can := Can{Trusted: true, Offline: false, Linux: true, Toolchain: true}
		made := goalsOf(t, can, &runs)
		made.found.run = func(context.Context, string, ...string) (json.RawMessage, error) {
			report := emptyReport()
			report.Complete, report.Targets = true, []string{"//:lib"}
			report.At = report.At.AddDate(1, 0, 0)

			return json.Marshal(report) //nolint:musttag // rtly reads its own report
		}
		changed := filepath.Join(filepath.Dir(made.file), filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(changed), 0o700)
		if err == nil {
			err = os.WriteFile(changed, []byte("one"), 0o600)
		}

		if err == nil {
			_, err = made.found.check(t.Context(), made.file)
		}

		if err != nil {
			t.Fatal(err)
		}

		marks := ViewAsk{ID: viewGoals, URI: made.uri, Node: nodeMarks, Position: nil}
		if got := icons(t, made.found, marks); got != "pass@1 pass@6" {
			t.Error(name, got)
		}

		err = os.WriteFile(changed, []byte("two"), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		want := iconChanged + "@1 " + iconChanged + "@6"
		if got := icons(t, made.found, marks); got != want {
			t.Error(name, got)
		}
	}
}

func TestALineFollowsWhatWasTypedDuringTheRun(t *testing.T) {
	t.Parallel()

	old := "a\nb\nc\n"
	for now, want := range map[string]int{old: 3, "new\n" + old: 4, "a\nc\n": 2} {
		if got := moved(old, now, 3); got != want {
			t.Error(strings.ReplaceAll(now, "\n", " "), got)
		}
	}
}

func TestTheEndOfStdinStopsWhatWasAsked(t *testing.T) {
	t.Parallel()

	stopped := false

	obey(strings.NewReader(""), func() {}, func() {}, func() { stopped = true })

	if !stopped {
		t.Error("the command runs on")
	}
}

func TestReadsNamesWhatACheckReads(t *testing.T) {
	t.Parallel()

	if !goals.Reads("a/BUILD") || goals.Reads("README.md") {
		t.Error("the list is wrong")
	}
}

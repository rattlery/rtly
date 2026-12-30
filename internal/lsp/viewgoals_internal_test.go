package lsp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/goals"
)

const viewGoals = "goals"

const checkedSource = "pub fn first(x: u32) -> u32\n{\n    x\n}\n\npub fn second(x: u32) -> u32\n{\n    x\n}\n"

type goalFile struct {
	found     *checker
	file, uri string
}

func goalsOf(t *testing.T, can Can, runs *[]string) goalFile {
	t.Helper()

	root := t.TempDir()
	file := filepath.Join(root, "lib.rt")

	err := os.WriteFile(file, []byte(checkedSource), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	child := Child{Program: ""} //nolint:exhaustruct_v5 // nothing is started
	server := New("dev", child, func(string) string { return root })
	found := newChecker(server)
	found.can = func(string) Can { return can }
	found.run = func(_ context.Context, _ string, args ...string) (json.RawMessage, error) {
		*runs = append(*runs, strings.Join(args, " "))
		report := emptyReport()
		report.Complete, report.Targets = false, []string{"//:lib"}
		goal := goals.Goal{ //nolint:exhaustruct_v5 // a bare goal
			File: "lib.rt", Function: "first", Line: 1, Column: 1, Statement: "x ≤ 1",
			Answer: "proof",
		}
		report.Goals = []goals.Goal{goal}
		report.At = report.At.AddDate(1, 0, 0)

		return json.Marshal(report) //nolint:musttag // rtly reads its own report
	}

	return goalFile{found: found, file: file, uri: fileURI(file)}
}

func icons(t *testing.T, found *checker, ask ViewAsk) string {
	t.Helper()

	page, err := found.view(t.Context(), ask)
	if err != nil {
		t.Fatal(err)
	}

	out := make([]string, 0, len(page.Nodes))
	for index := range page.Nodes {
		node := &page.Nodes[index]
		out = append(out, node.Icon+"@"+strconv.Itoa(1+node.Open.Range.Start.Line))
	}

	return strings.Join(out, " ")
}

func TestGoalsMoveWithTheirFunctionAndTurnGrey(t *testing.T) {
	t.Parallel()

	runs := []string{}
	can := Can{Trusted: true, Offline: false, Linux: true, Toolchain: true}
	made := goalsOf(t, can, &runs)
	found, file, uri := made.found, made.file, made.uri
	found.check(t.Context(), file)

	list := ViewAsk{ID: viewGoals, URI: uri, Node: "", Position: nil}
	marks := ViewAsk{ID: viewGoals, URI: uri, Node: nodeMarks, Position: nil}

	if got := icons(t, found, list); got != iconOpen+"@1" || len(runs) != 1 || runs[0] != "check" {
		t.Error(got, runs)
	}

	if got := icons(t, found, marks); got != iconOpen+"@1 @6" {
		t.Error(got)
	}

	for _, one := range []struct{ text, list string }{
		{"\n" + checkedSource, iconOpen + "@2"},
		{strings.Replace(checkedSource, "    x\n", "    x + 1\n", 1), iconChanged + "@1"},
	} {
		err := os.WriteFile(file, []byte(one.text), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		if got := icons(t, found, list); got != one.list {
			t.Error(got, one.list)
		}
	}
}

func TestNothingRunsWhereGoalsCannotBeChecked(t *testing.T) {
	t.Parallel()

	for _, one := range []struct {
		why string
		can Can
	}{
		{noCheckSystem, Can{Trusted: true, Offline: false, Linux: false, Toolchain: true}},
		{noCheckTrust, Can{Trusted: false, Offline: false, Linux: true, Toolchain: true}},
		{noCheckTools, Can{Trusted: true, Offline: false, Linux: true, Toolchain: false}},
	} {
		runs := []string{}
		made := goalsOf(t, one.can, &runs)
		found, uri := made.found, made.uri
		found.check(t.Context(), made.file)

		page, err := found.view(
			t.Context(),
			ViewAsk{ID: viewGoals, URI: uri, Node: "", Position: nil},
		)
		if err != nil || len(runs) != 0 || page.Markdown != one.why {
			t.Error(err, runs, page.Markdown)
		}
	}
}

func TestCheckArgumentsCarryThreadsAndExtras(t *testing.T) {
	t.Parallel()

	got := checkArgs(CheckSettings{On: "", Arguments: []string{"--x"}, Timeout: 0, Threads: 4})
	if strings.Join(got, " ") != "check -- --jobs=4 --x" {
		t.Error(got)
	}
}

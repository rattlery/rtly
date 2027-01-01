package lsp

import (
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/record"
)

func recordPage(t *testing.T, found *recorder, uri string) string {
	t.Helper()

	page, err := found.view(t.Context(), ViewAsk{
		ID: viewRecord, URI: uri, Node: "", Position: nil,
	})
	if err != nil {
		t.Fatal(err)
	}

	return page.Markdown + "\n" + shownNodes(page.Nodes, "")
}

func shownNodes(nodes []Node, indent string) string {
	var out strings.Builder

	for index := range nodes {
		node := &nodes[index]
		_, _ = out.WriteString(indent + node.Label + " | " + node.Detail + "\n")
		_, _ = out.WriteString(shownNodes(node.Children, indent+"  "))
	}

	return out.String()
}

func wants(t *testing.T, got string, want ...string) {
	t.Helper()

	for _, one := range want {
		if !strings.Contains(got, one) {
			t.Errorf("want %q in:\n%s", one, got)
		}
	}
}

func TestHistoryKeepsEveryRunWithItsTimePerTarget(t *testing.T) {
	t.Setenv("RTLY_CACHE", t.TempDir())

	runs := []string{}
	made := goalsOf(t, Can{Trusted: true, Offline: false, Linux: true, Toolchain: true}, &runs)
	registerRecord(made.found.server)
	found := made.found.server.keeps

	wants(t, recordPage(t, found, made.uri), "No run yet")

	_, err := made.found.check(t.Context(), made.file)
	if err != nil {
		t.Fatal(err)
	}

	root, ok := found.folder(made.uri)
	if !ok {
		t.Fatal("no folder")
	}

	tests := emptyReport()
	tests.At, tests.Complete = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC), true
	tests.Tests = []goals.Test{{
		Target: "//:unit", Name: "", Output: "", Took: 0, State: goals.Checked,
	}}
	found.keepTest(root, "//:unit", &tests, 2500*time.Millisecond)

	wants(
		t,
		recordPage(t, found, made.uri),
		"1 test target passed, took 2.5s",
		"//:unit | checked, 2.5s",
		"check | 1 open goal",
		"//:lib",
	)

	// What a terminal ran is taken from the report rtly kept, and the editor's time stays.
	terminal := emptyReport()
	terminal.At, terminal.Complete = tests.At.Add(time.Hour), true
	terminal.Targets = []string{"//:all", "//:cached"}
	terminal.CheckTimes = map[string]time.Duration{"//:all": 1200 * time.Millisecond}

	err = goals.Save(root, &terminal)
	if err != nil {
		t.Fatal(err)
	}

	wants(
		t,
		recordPage(t, found, made.uri),
		"check | checked\n",
		"//:all | 1.2s\n",
		"//:cached | \n",
	)

	_, all, err := record.Of(root).History(0, 1)
	if err != nil || all != 3 {
		t.Error(all, err)
	}
}

func TestOlderRunsAreBehindARowOfTheirOwn(t *testing.T) {
	t.Setenv("RTLY_CACHE", t.TempDir())

	root := t.TempDir()
	store := record.Of(root)

	for index := range shownRuns + 3 {
		report := emptyReport()
		report.At = time.Date(2030, 1, 1, 0, index, 0, 0, time.UTC)

		err := store.Keep(&record.Run{Report: report, Took: 0, Digest: ""})
		if err != nil {
			t.Fatal(err)
		}
	}

	if got := shownNodes(runNodes(store, 0, shownRuns), ""); !strings.Contains(got, "3 older") {
		t.Error(got)
	}

	if got := runNodes(store, shownRuns, shownRuns); len(got) != 3 {
		t.Error(len(got))
	}
}

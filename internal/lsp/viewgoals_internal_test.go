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
	"github.com/rattlery/rtly/internal/ide"
)

const (
	viewGoals      = "goals"
	firstFn        = "first"
	firstStatement = "x ≤ 1"
)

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
			File: "lib.rt", Function: firstFn, Line: 1, Column: 1, Statement: firstStatement,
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

	_, err := found.check(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}

	list := ViewAsk{ID: viewGoals, URI: uri, Node: "", Position: nil}
	marks := ViewAsk{ID: viewGoals, URI: uri, Node: nodeMarks, Position: nil}

	got := icons(t, found, list)
	if got != iconOpen+"@1" || len(runs) != 1 || runs[0] != "check --proofs" {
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

//nolint:exhaustruct_v5 // bare goals
func TestEveryEntryNamesItsFunctionStateAndPromise(t *testing.T) {
	t.Parallel()

	for want, goal := range map[string]goals.Goal{
		"lighten fails: result ≥ channel (channel = 1, by = 255)": {
			Function:  "lighten",
			Name:      "returns",
			Statement: "⟦result ≥ channel⟧ where channel = args.channel",
			Example:   []goals.Value{{Name: "channel", Text: "1"}, {Name: "by", Text: "255"}},
		},
		"caller open: a call needs x < 10": {
			Function: "caller", Name: "need-requires-clause-small", Statement: "⟦x < 10⟧",
		},
		"first open: x ≤ 1": {Function: firstFn, Statement: firstStatement},
		"first open":        {Function: firstFn},
	} {
		if got := entry(&goal); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}

	long := goals.Goal{Function: "f", Statement: strings.Repeat("x", 4000)}
	if got := []rune(entry(&long)); len(got) > 2*maxPart {
		t.Error(len(got))
	}
}

func onlyJudged(t *testing.T, found *checker, place *Place, path string) {
	t.Helper()

	if got := found.judged(t.Context(), *place); !got[path] || len(got) != 1 {
		t.Error(got)
	}
}

func TestAnOpenGoalShowsAboveItsFunctionAndLeavesTheOthersUnknown(t *testing.T) {
	t.Parallel()

	var runs []string

	made := goalsOf(t, Can{Trusted: true, Offline: false, Linux: true, Toolchain: true}, &runs)

	doc := Document{URI: made.uri, Path: made.file, Text: checkedSource, Version: 0}
	place := Place{File: ide.Read("lib.rt", checkedSource), Now: nil, Doc: doc, Offset: 0}

	if got := made.found.judged(t.Context(), place); len(got) != 0 {
		t.Error("nothing was checked yet:", got)
	}

	_, err := made.found.check(t.Context(), made.file)
	if err != nil {
		t.Fatal(err)
	}

	onlyJudged(t, made.found, &place, firstFn)

	lenses := made.found.lenses(t.Context(), place)
	if len(lenses) != 1 || lenses[0].Command.Title != "1 open goal" ||
		lenses[0].Range.Start.Line != 0 {
		t.Error(lenses)
	}

	page, err := made.found.view(t.Context(), ViewAsk{
		ID: viewGoals, URI: made.uri, Node: nodeMarks, Position: nil,
	})
	if err != nil || len(page.Nodes) != 2 ||
		page.Nodes[1].Tip != "Not known while another promise fails." {
		t.Error(page.Nodes, err)
	}
}

func TestAGoalAValueBreaksIsShownAsFailed(t *testing.T) {
	t.Parallel()

	var runs []string

	made := goalsOf(t, Can{Trusted: true, Offline: false, Linux: true, Toolchain: true}, &runs)
	made.found.run = func(context.Context, string, ...string) (json.RawMessage, error) {
		report := emptyReport()
		report.Goals = []goals.Goal{{ //nolint:exhaustruct_v5 // a bare goal
			File: "lib.rt", Function: firstFn, Line: 1, Column: 1, Statement: firstStatement,
			Example: []goals.Value{{Name: "x", Text: "2"}},
		}}
		report.At = report.At.AddDate(1, 0, 0)

		return json.Marshal(report) //nolint:musttag // rtly reads its own report
	}

	_, err := made.found.check(t.Context(), made.file)
	if err != nil {
		t.Fatal(err)
	}

	page, err := made.found.view(t.Context(),
		ViewAsk{ID: viewGoals, URI: made.uri, Node: "", Position: nil})
	if err != nil || len(page.Nodes) != 1 {
		t.Fatal(err, page.Nodes)
	}

	node := page.Nodes[0]
	if node.Icon != "error" || node.Label != "first fails: x ≤ 1 (x = 2)" || node.Detail != "" ||
		!strings.HasSuffix(node.Tip, "\nbreaks with x = 2") {
		t.Error(node.Icon, node.Label, node.Detail, node.Tip)
	}

	// The editor prints AsOf under the text, so the time is in one of them only.
	if page.AsOf != "" || strings.Count(page.Markdown, "Last checked ") != 1 {
		t.Error(page.AsOf, page.Markdown)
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

		_, err := found.check(t.Context(), made.file)
		if err != nil {
			t.Fatal(err)
		}

		page, err := found.view(
			t.Context(),
			ViewAsk{ID: viewGoals, URI: uri, Node: "", Position: nil},
		)
		if err != nil || len(runs) != 0 || !strings.HasPrefix(page.Markdown, one.why) {
			t.Error(err, runs, page.Markdown)
		}
	}
}

func TestCheckByHandNeedsTrustAndCanBeStopped(t *testing.T) {
	t.Parallel()

	var runs []string

	can := Can{Trusted: false, Offline: false, Linux: true, Toolchain: true}
	untrusted := goalsOf(t, can, &runs)

	_, err := untrusted.found.byHand(t.Context(), byHand(t, commandCheck, untrusted.uri))
	if err == nil || len(runs) != 0 {
		t.Fatal(err, runs)
	}

	can.Trusted = true
	found := goalsOf(t, can, &runs)
	started := make(chan struct{})
	found.found.run = func(ctx context.Context, _ string, _ ...string) (json.RawMessage, error) {
		close(started)
		<-ctx.Done()

		return nil, ctx.Err()
	}
	ended := make(chan any, 1)
	ask := byHand(t, commandCheck, found.uri)

	go func() {
		said, _ := found.found.byHand(t.Context(), ask) //nolint:errcheck // the answer tells
		ended <- said
	}()

	<-started

	_, err = found.found.byHand(t.Context(), byHand(t, commandStopCheck, found.uri))
	if err != nil {
		t.Fatal(err)
	}

	if said, ok := (<-ended).(map[string]bool); !ok || !said[checkStopped] {
		t.Fatal(said)
	}
}

func TestCheckRunsInTheBazelProjectWithoutRtlyToml(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	src := filepath.Join(root, "src")

	err := os.MkdirAll(src, 0o750)
	if err == nil {
		err = os.WriteFile(filepath.Join(root, moduleName), nil, 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}

	child := Child{Program: ""} //nolint:exhaustruct_v5 // nothing is started
	found := newChecker(New("dev", child, func(here string) string { return here }))

	got, known := found.server.checkDir(fileURI(filepath.Join(src, "lib.rt")))
	if !known || got != root {
		t.Error(got, root)
	}
}

func byHand(t *testing.T, command, uri string) json.RawMessage {
	t.Helper()

	raw, err := json.Marshal(commandParams{
		Command:   command,
		Arguments: []CommandArgs{{Folder: uri}}, //nolint:exhaustruct_v5 // a check takes the folder
	})
	if err != nil {
		t.Fatal(err)
	}

	return raw
}

func TestCheckArgumentsCarryThreadsAndExtras(t *testing.T) {
	t.Parallel()

	got := checkArgs(CheckSettings{On: "", Arguments: []string{"--x"}, Timeout: 0, Threads: 4})
	if strings.Join(got, " ") != "check --proofs -- --jobs=4 --x" {
		t.Error(got)
	}
}

package goals_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/ide"
)

func itoa(n int) string { return strconv.Itoa(n) }

const lib = "src/lib.rt"

const source = "pub fn first(x: u32) -> u32\n    ensures { result <= 100 }\n{\n    x % 65536\n}\n\n" +
	"pub fn second(x: u32) -> u32 {\n    x\n}\n"

func files(text string) map[string]*ide.File {
	return map[string]*ide.File{lib: ide.Read(lib, text)}
}

func all(string) bool { return true }

func add(h *goals.History, report goals.Report, text string) { //nolint:gocritic // a value to vary
	h.Add(&report, files(text), all)
}

func clean() goals.Report {
	return goals.Report{Complete: true} //nolint:exhaustruct_v5 // nothing was wrong
}

func openFirst() goals.Report {
	bare := goals.Goal{ //nolint:exhaustruct_v5 // a bare goal
		File: lib, Function: "first", Line: 2, Column: 1,
	}

	return goals.Report{ //nolint:exhaustruct_v5 // only what the case needs
		Goals: []goals.Goal{bare},
	}
}

func states(h *goals.History, text string, stale bool) []goals.State {
	functions := h.Functions(ide.Read(lib, text), true, stale)
	found := make([]goals.State, 0, len(functions))

	for _, one := range functions {
		found = append(found, one.State)
	}

	return found
}

func TestAGoalFollowsItsFunction(t *testing.T) {
	t.Parallel()

	var history goals.History

	add(&history, openFirst(), source)
	mark := history.Report.Goals[0].Mark

	for text, want := range map[string]struct {
		line int
		same bool
	}{
		source:                              {2, true},
		"// one\n\nfn zero() {}\n" + source: {5, true},
		"/// Says more.\n" + source:         {3, true},
		strings.Replace(source, "x % 65536", "x % 7", 1):           {2, false},
		strings.Replace(source, "pub fn first", "pub fn other", 1): {0, false},
	} {
		line, same := mark.Find(ide.Read(lib, text))
		if line != want.line || same != want.same {
			t.Error(text, line, same)
		}
	}
}

func TestOnlyACompleteRunOverUnchangedSourceMarksChecked(t *testing.T) {
	t.Parallel()

	var history goals.History

	add(&history, openFirst(), source)

	want := []goals.State{goals.Open, goals.NotRun}
	if got := states(&history, source, false); !slices.Equal(got, want) {
		t.Error(got)
	}

	add(&history, clean(), source)

	edited := strings.Replace(source, "    x\n", "    x + 0\n", 1)

	for _, one := range []struct {
		text  string
		want  []goals.State
		stale bool
	}{
		{source, []goals.State{goals.Checked, goals.Checked}, false},
		{source, []goals.State{goals.Changed, goals.Changed}, true},
		{edited, []goals.State{goals.Changed, goals.Changed}, true},
	} {
		if got := states(&history, one.text, one.stale); !slices.Equal(got, one.want) {
			t.Error(got, one.want)
		}
	}

	if got := history.Functions(ide.Read(lib, source), false, false); got[0].State != goals.NotRun {
		t.Error(got)
	}
}

func TestCheckedBeforeAndOpenNowNamesTheChangedLines(t *testing.T) {
	t.Parallel()

	var history goals.History

	add(&history, clean(), source)

	edited := strings.Replace(source, "x % 65536", "x % 7", 1)
	add(&history, openFirst(), edited)

	got := history.Functions(ide.Read(lib, edited), true, false)
	if !got[0].Lost || !slices.Equal(got[0].Since, []int{4}) || got[1].Lost {
		t.Error(got)
	}
}

func TestAnErrorOrABreakingValueFails(t *testing.T) {
	t.Parallel()

	var history goals.History

	report := openFirst()
	report.Goals[0].Example = []goals.Value{{Name: "x", Text: "1"}}
	report.Errors = []goals.Problem{{File: lib, Line: 8}} //nolint:exhaustruct_v5 // a bare error
	add(&history, report, source)

	want := []goals.State{goals.Failed, goals.Failed}
	if got := states(&history, source, false); !slices.Equal(got, want) {
		t.Error(got)
	}
}

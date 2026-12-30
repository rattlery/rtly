package goals

import (
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/ide"
)

// Function is what is known of one function now.
type Function struct {
	Path, Name string
	// Since holds the lines that changed since it was last checked, where it is open now.
	Since []int
	Line  int
	State State
	// Lost is set where it was checked before and is not proved now.
	Lost bool
}

// History keeps the last report, the source it was made from and what was checked before it.
type History struct {
	source map[string]*ide.File
	good   map[string]string
	Report Report
}

// Add takes the report of a run over source, keyed by the paths the report uses. covered tells
// whether the run's targets hold a file.
func (h *History) Add(report *Report, source map[string]*ide.File, covered func(string) bool) {
	h.Report, h.source = *report, source
	h.Report.Goals = slices.Clone(report.Goals)

	for place := range h.Report.Goals {
		goal := &h.Report.Goals[place]
		if code := source[goal.File]; code != nil {
			goal.Mark = MarkAt(code, goal.Line, goal.Column)
		}
	}

	if h.good == nil {
		h.good = map[string]string{}
	}

	if !report.Complete {
		return
	}

	for path, code := range source {
		if !covered(path) {
			continue
		}

		for index := range code.Items {
			item := &code.Items[index]
			if proved(item) && !h.hasGoal(path, item) {
				h.good[path+" "+item.Path] = text(code, item)
			}
		}
	}
}

// Functions gives the state of each function of f. covered tells whether the last run's targets
// hold the file, stale whether a file of the project changed since that run.
func (h *History) Functions(code *ide.File, covered, stale bool) []Function {
	var found []Function

	for index := range code.Items {
		item := &code.Items[index]
		if !proved(item) {
			continue
		}

		one := Function{
			Path: item.Path, Name: item.Name, Since: nil, Lost: false,
			Line: line(code, item.At.Start), State: h.state(code.Path, item, covered, stale),
		}

		if old, was := h.good[code.Path+" "+item.Path]; was &&
			(one.State == Open || one.State == Failed) {
			one.Lost = true
			one.Since = changedLines(old, text(code, item), line(code, item.Whole.Start))
		}

		found = append(found, one)
	}

	return found
}

func proved(item *ide.Item) bool { return item.Kind == ide.Func && !item.Test && !item.Ghost }

func (h *History) state(path string, item *ide.Item, covered, stale bool) State {
	old := h.source[path]
	if old == nil {
		return NotRun
	}

	before := Mark{Path: item.Path, Hash: item.Hash, Offset: 0}.item(old)

	switch {
	case before == nil || before.Hash != item.Hash:
		return Changed
	case h.failed(path, old, before):
		return Failed
	case h.hasGoal(path, before):
		return Open
	case !h.Report.Complete || !covered:
		return NotRun
	case stale:
		return Changed
	default:
		return Checked
	}
}

func (h *History) hasGoal(path string, item *ide.Item) bool {
	return slices.ContainsFunc(h.Report.Goals, func(goal Goal) bool {
		return goal.File == path && goal.Mark.Path == item.Path
	})
}

// failed tells of an error inside the item, or a value that breaks one of its contracts.
func (h *History) failed(path string, code *ide.File, item *ide.Item) bool {
	first, last := line(code, item.Whole.Start), line(code, item.Whole.End)

	return slices.ContainsFunc(h.Report.Errors, func(one Problem) bool {
		return one.File == path && one.Line >= first && one.Line <= last
	}) || slices.ContainsFunc(h.Report.Goals, func(goal Goal) bool {
		return goal.File == path && goal.Mark.Path == item.Path && len(goal.Example) > 0
	})
}

func line(code *ide.File, offset int) int {
	return 1 + strings.Count(code.Text[:min(offset, len(code.Text))], "\n")
}

func text(code *ide.File, item *ide.Item) string {
	return code.Text[item.Whole.Start:item.Whole.End]
}

// changedLines are the lines of now, counted from first, between what both texts start and end
// with.
func changedLines(old, now string, first int) []int {
	if old == now {
		return nil
	}

	was, current := strings.Split(old, "\n"), strings.Split(now, "\n")

	head := 0
	for head < min(len(was), len(current)) && was[head] == current[head] {
		head++
	}

	tail := 0
	for tail < min(len(was), len(current))-head && was[len(was)-1-tail] == current[len(current)-1-tail] {
		tail++
	}

	var found []int
	for at := head; at < max(len(current)-tail, head+1); at++ {
		found = append(found, first+min(at, len(current)-1))
	}

	return found
}

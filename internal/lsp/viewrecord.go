package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/record"
)

const (
	viewRecord     = "record"
	spentStep      = 100 * time.Millisecond
	nodeChecks     = "checks"
	nodeOlder      = "checks:older"
	shownRuns      = 20
	recordTime     = "2006-01-02 15:04:05"
	kindCheck      = "check"
	kindTest       = "test run"
	openFolderSaid = "Open a folder first."
)

// recorder keeps the history of checks and what was reviewed, and shows them.
type recorder struct {
	server *Server
	// warned holds the protected files that a warning stands on.
	warned map[string]bool
	// run checks the copy of the project at root, in the folder of that copy.
	run func(ctx context.Context, root, copied string, args ...string) (json.RawMessage, error)
	can func(uri string) Can
	// stop ends the planting that runs, and turn lets one at a time write the copy.
	stop context.CancelFunc
	turn sync.Mutex
	mu   sync.Mutex
}

func newRecorder(server *Server) *recorder {
	return &recorder{
		server: server,
		warned: map[string]bool{},
		can:    server.Can,
		stop:   nil,
		turn:   sync.Mutex{},
		mu:     sync.Mutex{},
		run: func(ctx context.Context, root, copied string, args ...string) (json.RawMessage, error) {
			child := server.Child
			// The copy is as trusted as the project it was made of.
			child.env = func(string) string { return server.childEnv(root) }

			return child.stoppable(ctx, copied, args...)
		},
	}
}

func registerRecord(s *Server) {
	found := newRecorder(s)
	s.keeps = found
	s.Listeners = append(s.Listeners, found.listen)
	s.Register(Feature{
		Hover: nil, Complete: nil, Actions: nil, Lenses: nil, Hints: nil,
		Changed: nil, Requests: nil,
		Commands: map[string]Handler{
			commandAccept: found.accept, commandProtect: found.protect,
			commandUnprotect: found.unprotect, commandReport: found.report,
			commandPlant: found.plant,
		},
		Views: map[string]func(context.Context, ViewAsk) (Page, error){viewRecord: found.view},
		Langs: []string{LanguageRattle, LanguageAntt}, Job: Errors,
	})
}

// keep adds a run to the history. A history that cannot be written must not fail the run.
func (r *recorder) keep(root string, run *record.Run) {
	if r == nil {
		return
	}

	err := record.Of(root).Keep(run)
	if err != nil {
		r.server.Notify(methodShowMessage, shownMessage{Type: logWarning, Message: err.Error()})

		return
	}

	r.server.Refresh(viewPrefix + viewRecord)
}

// checked records a check that gave a report.
func (r *recorder) checked(root string, failed error, run *record.Run) {
	if failed == nil {
		r.keep(root, run)
	}
}

// keepTest records the run of one test target with the time the editor measured.
func (r *recorder) keepTest(root, target string, report *goals.Report, took time.Duration) {
	if r == nil {
		return
	}

	kept := *report
	kept.Tests = slices.Clone(report.Tests)

	for index := range kept.Tests {
		if kept.Tests[index].Target == target {
			kept.Tests[index].Took = took
		}
	}

	r.keep(root, &record.Run{Report: kept, Took: took, Digest: ""})
}

// folder is what a view or command of the record is about: the folder that a check runs in.
func (r *recorder) folder(uri string) (string, bool) {
	dir, ok := r.server.viewFolder(uri)
	if !ok {
		return "", false
	}

	return bazel.RunDir(dir), true
}

func (r *recorder) view(ctx context.Context, ask ViewAsk) (Page, error) {
	root, ok := r.folder(ask.URI)
	if !ok {
		return pageOf("Record", openFolderSaid), nil
	}

	store := record.Of(root)

	// A run from a terminal is known only by the report that rtly kept of it.
	if last, dir, found := goals.Last(root); found && dir == root {
		err := store.Keep(&record.Run{Report: last, Took: 0, Digest: ""})
		if err != nil {
			return pageOf("Record", markdown(err.Error())), nil
		}
	}

	if ask.Node == nodeOlder {
		return pageOf("Record", "", runNodes(store, shownRuns, int(^uint(0)>>1)-shownRuns)...), nil
	}

	if ask.Node == nodeSuggest {
		return pageOf("Record", "", r.suggestions(ctx, root)...), nil
	}

	return pageOf("Record", "",
		group(nodeChecks, "Checks", runNodes(store, 0, shownRuns)),
		r.reviewed(ctx, root, ask.URI),
		r.guarded(ctx, root, ask.URI),
		r.mistakes(ctx, root, ask.URI),
		suggestRow(root),
		row(nodeProof, "Proof report", "",
			projectAct("Write a proof report", commandReport, "", argsOf(ask.URI))),
	), nil
}

// runNodes lists count runs from the one at first, and then a row for those after them.
func runNodes(store record.Store, first, count int) []Node {
	runs, all, err := store.History(first, count)
	if err != nil {
		return []Node{row(nodeChecks+":error", plain(err.Error()), "")}
	}

	out := make([]Node, 0, len(runs)+1)
	for index := range runs {
		out = append(out, runNode(&runs[index]))
	}

	if older := all - first - len(runs); older > 0 {
		more := row(nodeOlder, strconv.Itoa(older)+" older", "")
		more.More = true
		out = append(out, more)
	}

	if all == 0 {
		out = append(out, row(nodeChecks+":none", "No run yet. Save a file to check it.", ""))
	}

	return out
}

func runNode(run *record.Run) Node {
	report := &run.Report
	runID := nodeChecks + ":" + strconv.FormatInt(report.At.UnixNano(), 10)
	kind, said := kindCheck, outcome(report)

	if len(report.Tests) > 0 {
		kind = kindTest
		said = tested(report.Tests)
	}

	if run.Took > 0 {
		said += ", took " + spent(run.Took)
	}

	node := row(runID, report.At.Format(recordTime)+" "+kind, said)
	node.Children = targetsOf(runID, run)

	return node
}

// outcome is what the compiler said of a check, and no more than that.
func outcome(report *goals.Report) string {
	open, failed := counted(len(report.Goals), "open goal"), counted(len(report.Errors), "error")

	switch {
	case len(report.Goals)+len(report.Errors) > 0:
		return strings.Trim(open+", "+failed, ", ")
	case report.Nothing != "":
		return report.Nothing
	case report.Complete && len(report.Left) > 0:
		return "not everything was checked"
	case report.Complete:
		return "checked"
	default:
		return "did not finish"
	}
}

func counted(count int, noun string) string {
	switch count {
	case 0:
		return ""
	case 1:
		return "1 " + noun
	default:
		return fmt.Sprintf("%d %ss", count, noun)
	}
}

func tested(tests []goals.Test) string {
	failed := 0

	for _, one := range tests {
		if one.State != goals.Checked {
			failed++
		}
	}

	if failed > 0 {
		return fmt.Sprintf("%d of %d failed", failed, len(tests))
	}

	return counted(len(tests), "test target") + " passed"
}

// targetsOf lists the targets of a run, with the time of each where it is known.
func targetsOf(runID string, run *record.Run) []Node {
	var out []Node

	for _, one := range run.Report.Tests {
		said := testPassed
		if one.State != goals.Checked {
			said = testFailed
		}

		if one.Took > 0 {
			said += ", " + spent(one.Took)
		}

		out = append(out, row(runID+":"+one.Target, plain(one.Target), said))
	}

	if len(out) > 0 {
		return out
	}

	for _, target := range run.Report.Targets {
		said := ""
		if took, timed := run.Report.CheckTimes[target]; timed {
			said = spent(took)
		}

		out = append(out, row(runID+":"+target, plain(target), said))
	}

	return out
}

func spent(took time.Duration) string {
	step := spentStep
	if took < spentStep {
		step = time.Millisecond
	}

	return took.Round(step).String()
}

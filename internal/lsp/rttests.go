package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/goals"
)

const (
	methodTests     = "rattlery/tests"
	methodRunTests  = "rattlery/runTests"
	methodTestEvent = "rattlery/testEvent"
	viewTests       = "tests"
)

const (
	testPassed = "checked"
	testFailed = "failed"
	testNotRun = "notRun"
)

const (
	noRunSystem = "Running needs x86-64 Linux: open the folder in WSL or over SSH."
	noRunTrust  = "Trust this folder to build and run it."
	noRunTools  = "No Rattle toolchain yet: run `rtly toolchain install` or the install action."
)

// testID names a test. The name is empty: rtly reports a result for a whole target only.
type testID struct {
	Target string `json:"target"`
	Name   string `json:"name"`
}

type testEntry struct {
	Open   *Location `json:"open,omitempty"`
	Target string    `json:"target"`
	Name   string    `json:"name"`
	State  string    `json:"state"`
	Output string    `json:"output,omitempty"`
	Took   int64     `json:"took,omitempty"`
	TookAt int64     `json:"tookAt,omitempty"`
}

type testsAsk struct {
	URI string `json:"uri"`
	// Tests is left out to run all.
	Tests []testID `json:"tests"`
}

// runner lists the test targets of a project and runs them one at a time.
type runner struct {
	server *Server
	run    func(ctx context.Context, dir string, args ...string) (json.RawMessage, error)
	can    func(uri string) Can
	tell   func(method string, params any)
	// listed is what the editor last got of each project.
	listed map[string]string
	mu     sync.Mutex
}

func newRunner(server *Server) *runner {
	return &runner{
		server: server,
		run: func(ctx context.Context, dir string, args ...string) (json.RawMessage, error) {
			return server.Child.stoppable(ctx, dir, args...)
		},
		can:    server.Can,
		tell:   server.Notify,
		listed: map[string]string{},
		mu:     sync.Mutex{},
	}
}

func (r *runner) blocked(uri string) string {
	switch can := r.can(uri); {
	case !can.Linux:
		return noRunSystem
	case !can.Trusted:
		return noRunTrust + r.server.howToTrust()
	case !can.Toolchain:
		return noTools(noRunTools, ".")
	default:
		return ""
	}
}

// asked reads a request about the tests of an open folder.
func (r *runner) asked(raw json.RawMessage) (testsAsk, string, error) {
	var ask testsAsk

	err := json.Unmarshal(raw, &ask)
	root, known := r.server.ProjectDir(ask.URI)

	if err != nil || !known || !r.server.inWorkspace(ask.URI) {
		return ask, "", &Error{
			Code:    codeInvalidParams,
			Message: "the folder is not one open in the editor",
		}
	}

	return ask, root, nil
}

func testTargets(root string) []claims.Target {
	return slices.DeleteFunc(
		claims.Targets(root),
		func(one claims.Target) bool { return !one.Test },
	)
}

func entryOf(root string, target *claims.Target) testEntry {
	start := Position{Line: target.Line - 1, Character: 0}

	return testEntry{
		Open: &Location{
			URI:   fileURI(filepath.Join(root, filepath.FromSlash(target.File))),
			Range: Range{Start: start, End: start},
		},
		Target: target.Label, Name: "", State: testNotRun, Output: "", Took: 0, TookAt: 0,
	}
}

// list reads the BUILD files only, so it answers in an untrusted folder too.
func (r *runner) list(_ context.Context, raw json.RawMessage) (any, error) {
	_, root, err := r.asked(raw)
	if err != nil {
		return nil, err
	}

	targets := testTargets(root)

	r.mu.Lock()
	r.listed[root] = fmt.Sprint(targets)
	r.mu.Unlock()

	out := make([]testEntry, 0, len(targets))
	for index := range targets {
		out = append(out, entryOf(root, &targets[index]))
	}

	return map[string][]testEntry{viewTests: out}, nil
}

func (r *runner) listen(method, file string) {
	if (method != methodSave && method != methodWatched) ||
		!slices.Contains(bazel.BuildNames(), filepath.Base(file)) {
		return
	}

	r.server.background(func(context.Context) {
		root, known := r.server.ProjectDir(fileURI(file))
		if !known {
			return
		}

		now := fmt.Sprint(testTargets(root))

		r.mu.Lock()
		before, listed := r.listed[root]
		changed := listed && before != now

		if changed {
			r.listed[root] = now
		}
		r.mu.Unlock()

		if changed {
			r.tell(methodViewChanged, map[string]any{"id": viewTests})
		}
	})
}

// runTests sends a testEvent as each target ends and answers when the run is over.
func (r *runner) runTests(ctx context.Context, raw json.RawMessage) (any, error) {
	ask, root, err := r.asked(raw)
	if err != nil {
		return nil, err
	}

	if why := r.blocked(ask.URI); why != "" {
		return nil, &Error{Code: codeInvalidParams, Message: why}
	}

	// Only a label read from a BUILD file reaches the command line.
	targets := testTargets(root)
	for index := range targets {
		target := &targets[index]
		if ask.Tests != nil && !slices.Contains(ask.Tests, testID{Target: target.Label, Name: ""}) {
			continue
		}

		start := time.Now()

		reply, err := r.run(ctx, root, "test", "--", target.Label)
		if err != nil {
			return nil, err
		}

		var report goals.Report

		err = json.Unmarshal(reply, &report) //nolint:musttag // rtly reads its own report
		if err != nil {
			return nil, fmt.Errorf("rtly test: %w", err)
		}

		took := time.Since(start)
		r.server.keeps.keepTest(root, target.Label, &report, took)

		done := entryOf(root, target)
		done.Took, done.TookAt = max(1, took.Milliseconds()), time.Now().UnixMilli()
		done.ended(&report)
		r.tell(methodTestEvent, done)
	}

	return struct{}{}, nil
}

// ended sets how the run of the target went. A target the run built whole but lists no result
// for was skipped.
func (e *testEntry) ended(report *goals.Report) {
	for _, one := range report.Tests {
		if one.Target == e.Target {
			e.State, e.Output = testFailed, one.Output
			if one.State == goals.Checked {
				e.State = testPassed
			}

			return
		}
	}

	if report.Complete {
		return
	}

	said := make([]string, 0, len(report.Errors))
	for _, one := range report.Errors {
		said = append(said, fmt.Sprintf("%s:%d: %s", one.File, one.Line, one.Text))
	}

	e.State, e.Output = testFailed, strings.Join(said, "\n")
	if len(said) == 0 {
		e.Output = report.Raw
	}
}

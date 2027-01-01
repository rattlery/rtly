package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/ide"
)

var errCrashed = errors.New("rtly test: it broke")

// runnerOn is a runner on testdata/run with a stand-in for rtly, which notes what it is told.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func runnerOn(t *testing.T, can Can, said *[]string) (*runner, string) {
	t.Helper()

	root, err := filepath.Abs("testdata/run")
	if err != nil {
		t.Fatal(err)
	}

	child := Child{Program: ""} //nolint:exhaustruct_v5 // nothing is started
	found := newRunner(New("dev", child, func(string) string { return root }))
	found.can = func(string) Can { return can }
	found.tell = func(_ string, params any) {
		if one, ok := params.(testEntry); ok {
			*said = append(*said, one.Target+" "+one.State+" "+one.Output)
		}
	}
	found.run = func(_ context.Context, _ string, args ...string) (json.RawMessage, error) {
		label := args[len(args)-1]
		report := emptyReport()
		report.Complete = true
		one := goals.Test{Target: label, Name: "", Output: "", Took: 0, State: goals.Checked}

		switch strings.Join(args, " ") {
		case "test -- //:passes":
			report.Tests = []goals.Test{one}
		case "test -- //:fails":
			one.State, one.Output = goals.Failed, "left != right"
			report.Tests, report.Complete = []goals.Test{one}, false
		case "test -- //:skips":
		case "test -- //:broken":
			report.Complete = false
			wrong := goals.Problem{File: "src/main.rt", Code: "", Text: "no", Line: 2, Column: 1}
			report.Errors = []goals.Problem{wrong}
		default:
			return nil, errCrashed
		}

		return json.Marshal(report) //nolint:musttag // rtly reads its own report
	}

	return found, fileURI(root)
}

func TestEachEndOfATestRunShows(t *testing.T) {
	t.Parallel()

	said := []string{}
	can := Can{Trusted: true, Offline: false, Linux: true, Toolchain: true}
	found, folder := runnerOn(t, can, &said)

	_, err := found.runTests(t.Context(), json.RawMessage(`{"uri":"`+folder+`"}`))
	if !errors.Is(err, errCrashed) {
		t.Errorf("the crash: %v", err)
	}

	want := "//:passes checked |//:fails failed left != right|//:skips notRun |" +
		"//:broken failed src/main.rt:2: no"
	if got := strings.Join(said, "|"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	said = said[:0]
	_, err = found.runTests(t.Context(), json.RawMessage(
		`{"uri":"`+folder+`","tests":[{"target":"//:fails","name":""},{"target":"-x","name":""}]}`))

	if err != nil || len(said) != 1 {
		t.Errorf("the chosen one: %v %v", err, said)
	}
}

func TestLensesOnlyWhereTheyCanRun(t *testing.T) {
	t.Parallel()

	for trusted, want := range map[bool]string{
		false: "",
		true: "Run //:app@1 Build //:app@1 Test passes //:passes@8 Test fails //:fails@8 " +
			"Test skips //:skips@8 Test broken //:broken@8 Test crashes //:crashes@8 ",
	} {
		can := Can{Trusted: trusted, Offline: false, Linux: true, Toolchain: true}
		found, folder := runnerOn(t, can, &[]string{})
		root, _ := PathOf(folder)
		file := filepath.Join(root, "src", "main.rt")

		text, err := os.ReadFile(file) //nolint:gosec // testdata
		if err != nil {
			t.Fatal(err)
		}

		doc := Document{URI: fileURI(file), Path: file, Text: string(text), Version: 0}

		var got strings.Builder

		for _, one := range found.lenses(t.Context(), Place{
			File: ide.Read(file, doc.Text), Now: nil, Doc: doc, Offset: 0,
		}) {
			args, ok := one.Command.Arguments[0].(map[string]string)
			if !ok {
				t.Fatalf("arguments %v", one.Command.Arguments)
			}

			fmt.Fprintf(
				&got,
				"%s %s@%d ",
				one.Command.Title,
				args["target"],
				1+one.Range.Start.Line,
			)
		}

		if got.String() != want {
			t.Errorf("trusted %v: %q", trusted, got.String())
		}
	}
}

func TestATestResultSaysWhenItEnded(t *testing.T) {
	t.Parallel()

	can := Can{Trusted: true, Offline: false, Linux: true, Toolchain: true}
	found, folder := runnerOn(t, can, &[]string{})

	var ended []testEntry

	found.tell = func(_ string, params any) {
		if one, ok := params.(testEntry); ok {
			ended = append(ended, one)
		}
	}

	beforeMs := time.Now().UnixMilli()

	_, err := found.runTests(t.Context(), json.RawMessage(
		`{"uri":"`+folder+`","tests":[{"target":"//:passes","name":""}]}`))
	if err != nil || len(ended) != 1 || !endedSince(ended[0].TookAt, beforeMs) {
		t.Errorf("%+v %v", ended, err)
	}
}

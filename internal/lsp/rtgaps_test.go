package lsp_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/lsp"
)

const (
	argumentsField = "arguments"
	inputsField    = "inputs"
	nameField      = "name"
)

func TestContractGapLineAndItsAnswers(t *testing.T) {
	t.Parallel()

	session := start(t, func(s *lsp.Server) { s.ServeFeatures() })
	session.initialize(map[string]any{})

	uri := uriOf(filepath.Join(t.TempDir(), "lib.rt"))
	session.notify("textDocument/didOpen", open(uri, "pub fn low(a: u32, b: u32) -> u32\n"+
		"    ensures { result ≤ a }\n{ if a < b { a } else { b } }\n"))

	where := map[string]any{textDocument: map[string]any{uriKey: uri}}
	lenses := session.answer("textDocument/codeLens", where)

	for until := time.Now().Add(20 * time.Second); !strings.Contains(lenses, "Contract also allows "); {
		if time.Now().After(until) {
			t.Fatal("no line:", lenses)
		}

		time.Sleep(20 * time.Millisecond)

		lenses = session.answer("textDocument/codeLens", where)
	}

	run := func(command string, args map[string]any) string {
		args[uriKey], args[nameField] = uri, "low"

		return session.answer("workspace/executeCommand", struct {
			Command   string           `json:"command"`
			Arguments []map[string]any `json:"arguments"`
		}{command, []map[string]any{args}})
	}

	page := run("rattlery.server.contractGaps", map[string]any{"draw": true})

	params := `"params":[{"name":"a","type":"u32"},{"name":"b","type":"u32"}]`
	for _, want := range []string{"the code gives", "The contract also allows", params} {
		if !strings.Contains(page, want) {
			t.Error(want, "is not in", page)
		}
	}

	typed := run("rattlery.server.tryContract", map[string]any{inputsField: []string{"7", "2"}})
	if !strings.Contains(typed, "For 7, 2 the code gives 2. The contract also allows") {
		t.Error(typed)
	}

	if !strings.Contains(typed, params) {
		t.Error(typed)
	}

	commented := run("rattlery.server.tryContract", map[string]any{
		inputsField: []string{"/*[a](command:x)*/ 7", "2"},
	})
	if !strings.Contains(commented, "For 7, 2 the code") ||
		strings.Contains(commented, "command:x") {
		t.Error(commented)
	}

	refusals(t, session.call, uri)
}

func TestACleanSearchSaysThatNothingWasChecked(t *testing.T) {
	t.Parallel()

	session := start(t, func(s *lsp.Server) { s.ServeFeatures() })
	session.initialize(map[string]any{})

	uri := uriOf(filepath.Join(t.TempDir(), "lib.rt"))
	session.notify("textDocument/didOpen", open(uri, "pub fn same(a: u32) -> u32\n"+
		"    ensures { result ≡ a }\n{ a }\n"))

	where := map[string]any{textDocument: map[string]any{uriKey: uri}}
	lenses := session.answer("textDocument/codeLens", where)

	for until := time.Now().Add(20 * time.Second); !strings.Contains(lenses, "No other answer"); {
		if time.Now().After(until) {
			t.Fatal("no line:", lenses)
		}

		time.Sleep(20 * time.Millisecond)

		lenses = session.answer("textDocument/codeLens", where)
	}

	if !strings.Contains(lenses, ", not checked yet") {
		t.Error(lenses)
	}
}

func refusals(t *testing.T, call func(string, any) (map[string]any, errorCode), uri string) {
	t.Helper()

	code := func(name string, inputs ...string) errorCode {
		_, got := call("workspace/executeCommand", map[string]any{
			commandField:   "rattlery.server.tryContract",
			argumentsField: []map[string]any{{uriKey: uri, nameField: name, inputsField: inputs}},
		})

		return got
	}

	for got, want := range map[errorCode]errorCode{
		code("low", "-1", "2"): -32602,
		code("low", "1"):       -32803,
		code("other", "1"):     -32803,
	} {
		if got != want {
			t.Error(got, want)
		}
	}
}

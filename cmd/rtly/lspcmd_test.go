package main

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestLSPTakesWhatEditorsAddAndNothingElse(t *testing.T) {
	t.Parallel()

	for args, want := range map[string]int{
		"--stdio": exitOK, "--clientProcessId=4711": exitOK, "--stdio --clientProcessId=1": exitOK,
		"--stdi": exitUsage, "--clientProcessId": exitUsage, "--clientProcessId=x": exitUsage,
		"--stdio=1": exitUsage, "--port=1": exitUsage, "stdio": exitUsage,
		"--stdio --clientProcessId=1 --stdio": exitUsage,
	} {
		var out, said bytes.Buffer

		line := append([]string{cmdLSP}, strings.Fields(args)...)

		code := run(context.Background(), line, strings.NewReader(""), &out, &said)
		if code != want {
			t.Errorf("%s: %d, want %d, %q", args, code, want, said.String())
		}
	}
}

func TestLSPServesOverStdio(t *testing.T) {
	t.Parallel()

	framed := func(bodies ...string) *strings.Reader {
		var all strings.Builder
		for _, body := range bodies {
			fmt.Fprintf(&all, "Content-Length: %d\r\n\r\n%s", len(body), body)
		}

		return strings.NewReader(all.String())
	}

	var out, said bytes.Buffer

	code := run(context.Background(), []string{cmdLSP}, framed(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"shutdown"}`,
		`{"jsonrpc":"2.0","method":"exit"}`,
	), &out, &said)
	if code != exitOK || !strings.HasPrefix(out.String(), "Content-Length: ") ||
		!strings.Contains(out.String(), `"name":"rtly"`) {
		t.Errorf("code %d, out %q, stderr %q", code, out.String(), said.String())
	}

	code = run(context.Background(), []string{cmdLSP},
		framed(`{"jsonrpc":"2.0","method":"exit"}`), &out, &said)
	if code != exitRefused {
		t.Errorf("exit without shutdown: %d", code)
	}
}

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

const cmdVersion = "version"

func TestRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		out  string
		args []string
		code int
	}{
		{name: "version", args: []string{cmdVersion}, code: exitOK, out: "rtly "},
		{name: "none", args: nil, code: exitUsage, out: ""},
		{name: "unknown", args: []string{"nope"}, code: exitUsage, out: ""},
		{name: "extra", args: []string{cmdVersion, "x"}, code: exitUsage, out: ""},
		{name: "add alone", args: []string{"add"}, code: exitUsage, out: ""},
		{name: "publish many", args: []string{"publish", "a", "b"}, code: exitUsage, out: ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer

			code := run(
				context.Background(),
				test.args,
				strings.NewReader(""),
				&stdout,
				&stderr,
			)
			if code != test.code {
				t.Errorf("code = %d, want %d", code, test.code)
			}

			if !strings.HasPrefix(stdout.String(), test.out) {
				t.Errorf("stdout = %q, want prefix %q", stdout.String(), test.out)
			}
		})
	}
}

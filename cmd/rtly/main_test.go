package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		out  string
		args []string
		code int
	}{
		{name: "version", args: []string{"version"}, code: exitOK, out: "rtly "},
		{name: "none", args: nil, code: exitUsage, out: ""},
		{name: "unknown", args: []string{"nope"}, code: exitUsage, out: ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			var stdout, stderr bytes.Buffer

			if code := run(test.args, &stdout, &stderr); code != test.code {
				t.Errorf("code = %d, want %d", code, test.code)
			}

			if !strings.HasPrefix(stdout.String(), test.out) {
				t.Errorf("stdout = %q, want prefix %q", stdout.String(), test.out)
			}
		})
	}
}

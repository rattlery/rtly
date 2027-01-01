package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestTestAndCheckJSONCarryTheirWarnings(t *testing.T) {
	ctx := testProject(t)
	t.Setenv("GITHUB_ACTIONS", strconv.FormatBool(true))

	low := filepath.Join(t.TempDir(), "meminfo")
	put(t, low, "MemTotal:        8000000 kB\n")

	host := thisMachine(ctx)
	host.meminfo = low
	ctx = context.WithValue(ctx, machineKey{}, host)

	var argv []string

	ctx = fakeTester(ctx, exitOK, builtEvent("//:mylib"), &argv)

	for _, command := range []string{cmdTest, cmdCheck} {
		var out, said strings.Builder

		code := run(ctx, []string{command, flagJSON}, strings.NewReader(""), &out, &said)

		var reply struct {
			Warnings []string `json:"warnings"`
		}

		err := json.Unmarshal([]byte(out.String()), &reply)
		if err != nil || code != exitOK ||
			!slices.ContainsFunc(reply.Warnings, func(warning string) bool {
				return strings.HasPrefix(warning, "This machine has 7.6 GB")
			}) {
			t.Fatal(command, code, err, out.String(), said.String())
		}
	}
}

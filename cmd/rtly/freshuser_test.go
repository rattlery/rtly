package main

import (
	"context"
	"strings"
	"testing"
)

func TestHelpAddSaysDevNeedsNoTo(t *testing.T) {
	t.Parallel()

	_, out, _ := runCLI(t, cmdHelp, cmdAdd)
	lacks(t, out, "--dev needs --to")
	has(t, out, "only --to")
}

func TestAuditSaysABrokenRtlyToml(t *testing.T) { //nolint:paralleltest // t.Chdir
	wireHub(t)
	mustRun(t, cmdAdd, oneName)

	for _, broken := range []string{"mintier = \"re-checked\"\n", "min_tier = re-checked\n"} {
		writeFile(t, "rtly.toml", broken)

		for _, args := range [][]string{{cmdAudit}, {cmdAudit, flagCalls}} {
			code, out, errText := runCLI(t, args...)
			if code != exitUsage || !strings.Contains(errText, "rtly.toml is malformed") ||
				!strings.Contains(out, "Nothing yanked, deprecated or advised in 1 package.") ||
				strings.Contains(out, "No problems found") {
				t.Errorf("%v: code %d, out %q, err %q", args, code, out, errText)
			}
		}
	}
}

func TestNoLockNamesTheAddCommand(t *testing.T) { //nolint:paralleltest // t.Chdir
	t.Chdir(t.TempDir())

	for _, args := range [][]string{{cmdAudit}, {"outdated"}, {"tree"}} {
		_, _, errText := runCLI(t, args...)
		has(t, errText, "rtly add <github.com/owner/name>")
	}
}

func TestRecheckNamesTheWaysToLinux(t *testing.T) {
	t.Parallel()

	var deps env

	err := recheckCmd(context.Background(), deps, []string{"github.com/acme/widgets"})
	if exit, _ := recheckExit(err); exit != exitUnsupported {
		t.Fatal(exit, err)
	}

	has(t, err.Error(), "needs x86-64 Linux: run rtly recheck "+onLinux(context.Background()))
	has(t, err.Error(), "a Linux VM or a CI job")
}

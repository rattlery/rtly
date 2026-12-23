package main

import "testing"

func TestOutdatedAndAuditTakeOneName(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t)
	mustRun(t, cmdAdd, lib100)

	for _, command := range []string{cmdOutdated, cmdAudit} {
		mustRun(t, command, leafName)
		mustRun(t, command, "leaf")

		code, out, errText := runCLI(t, command, "github.com/acme/none")
		if code != exitRefused {
			t.Fatal(command, code, out, errText)
		}

		has(t, errText, "github.com/acme/none is not in rtly.lock")
	}

	has(t, mustRun(t, cmdAudit, leafName), "1 package")
}

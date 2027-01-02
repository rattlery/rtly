package main

import "testing"

func TestSearchOfflineRepeatsASearchMadeHere(t *testing.T) { //nolint:paralleltest // t.Chdir
	replyHub(
		t,
		`{"packages":[{"owner":"github.com/acme","name":"uuid","latest":"1.0.0"}],"total":1}`,
	)
	mustRun(t, cmdSearch, "uuid")

	code, out, errText := runCLI(t, cmdSearch, "uuid", flagOffline)
	if code != exitOK {
		t.Fatal(code, out, errText)
	}

	has(t, out, "github.com/acme/uuid 1.0.0  ")
	has(t, errText, "offline, what is known of this search dates from 2")
}

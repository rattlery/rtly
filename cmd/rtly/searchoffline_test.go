package main

import "testing"

func TestSearchOfflineRepeatsASearchMadeHere(t *testing.T) { //nolint:paralleltest // t.Chdir
	replyHub(
		t,
		`{"packages":[{"owner":"github.com/acme","name":"uuid","latest":"1.0.0"}],"total":1}`,
	)
	mustRun(t, cmdSearch, "uuid")

	has(t, mustRun(t, cmdSearch, "uuid", flagOffline), "github.com/acme/uuid 1.0.0  ")
}

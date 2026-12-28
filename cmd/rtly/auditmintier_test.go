package main

import (
	"os"
	"testing"
)

func TestAuditWarnsOfAnUnknownMinTier(t *testing.T) { //nolint:paralleltest // t.Chdir
	callsHub(t)

	err := os.WriteFile("rtly.toml", []byte("min_tier = \"rechecked\"\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	has(t, mustRun(t, cmdAudit), `Warning: min_tier in rtly.toml is "rechecked"`, "re-checked")
}

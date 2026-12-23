package main

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
)

func TestAdapterGivesOnlyTheJSON(t *testing.T) { //nolint:paralleltest // the adapter changes folder
	out, _ := adapter{busy: &sync.Mutex{}}.Run(
		context.Background(), t.TempDir(), []string{cmdPublish, flagDryRun, flagJSON},
	)

	var reply map[string]any

	err := json.Unmarshal([]byte(out), &reply)
	if err != nil || reply["dry_run"] == nil {
		t.Fatalf("%v %q", err, out)
	}
}

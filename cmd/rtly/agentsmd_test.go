package main

import (
	"strings"
	"testing"
)

func TestAgentsFileSaysWhoWiresAndWhoRaises(t *testing.T) {
	t.Parallel()

	for _, want := range []string{"rtly add writes the dependency into BUILD.bazel itself", "rtly bump patch"} {
		if !strings.Contains(newAgents, want) {
			t.Error(want)
		}
	}

	if strings.Index(newAgents, "rtly bump patch") > strings.Index(newAgents, "rtly init  ") {
		t.Error("the version is raised before rattlery.json is updated")
	}
}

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

	if !strings.Contains(
		newAgents,
		"For a later release run rtly bump patch (or minor, major) first.",
	) {
		t.Error("a later release does not start with a raised version")
	}
}

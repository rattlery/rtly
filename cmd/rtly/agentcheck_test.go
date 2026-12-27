package main

import "testing"

func TestDoctorJSONNamesTheAgentsCheck(t *testing.T) {
	t.Parallel()

	got := doctorChecks([]string{"INFO  AI agents without rtly: Cursor (rtly mcp install)"})

	if len(got) != 2 || got[0][keyName] != "AI" || got[1][keyName] != "agents" ||
		got[1]["text"] != "without rtly: Cursor (rtly mcp install)" {
		t.Fatal(got)
	}
}

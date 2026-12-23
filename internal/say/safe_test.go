package say_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/say"
)

func TestCleanDropsControlsAndWorkflowCommands(t *testing.T) {
	t.Parallel()

	got := say.Clean("a\x1b[2J\r\tb\n  ::::error::c\nstd::io")
	if want := "a[2J\tb\n  error::c\nstd::io"; got != want {
		t.Fatalf("%q", got)
	}

	got = say.Clean("Fine ##[error]a ####[[b")
	if want := "Fine error]a b"; got != want {
		t.Fatalf("%q", got)
	}

	encoded := say.JSON([]byte(`{"d":"##[error]"}`))

	var value map[string]string

	err := json.Unmarshal(encoded, &value)
	if err != nil || value["d"] != "##[error]" || strings.Contains(string(encoded), "##[") {
		t.Fatal(string(encoded), err)
	}
}

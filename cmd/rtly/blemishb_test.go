package main

import (
	"testing"
)

func TestCheckAndTestFailingEarlyAnswerInJSON(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, name := range []string{cmdCheck, cmdTest} {
		code, out, errText := runCLI(t, name, flagJSON)
		if code == exitOK {
			t.Fatal(out, errText)
		}

		failed, ok := replyOf(t, out)[keyError].(map[string]any)
		if !ok || failed["message"] == "" {
			t.Fatal(name, out)
		}
	}
}

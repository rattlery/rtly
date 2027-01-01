package main

import (
	"bytes"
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

func TestJSONKeepsAngleBrackets(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	err := printJSON(&out, map[string]string{"signature": "fn a() -> Vec<u8>"})
	if err != nil {
		t.Fatal(err)
	}

	has(t, out.String(), "-> Vec<u8>")
	has(t, laidOut(out.Bytes(), "Warning: x.\n"), "-> Vec<u8>")
}

package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func answering(change func(map[string]any)) func(string, []byte) []byte {
	return func(path string, body []byte) []byte {
		if path != "/v0/publish" {
			return body
		}

		var answer map[string]any
		if json.Unmarshal(body, &answer) != nil {
			return body
		}

		change(answer)

		out, err := json.Marshal(answer)
		if err != nil {
			return body
		}

		return out
	}
}

func breaking(prefix string) func(string, []byte) []byte {
	return func(path string, body []byte) []byte {
		if !strings.HasPrefix(path, prefix) {
			return body
		}

		out := []byte(strings.Replace(string(body), "1.0.0", "1.0.1", 1))
		if prefix == "/v0/log/proof/" {
			out = append([]byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n"), body...)
		}

		return out
	}
}

type receiptCase struct {
	mutate func(string, []byte) []byte
	state  string
	code   int
}

func TestPublishChecksTheHubsAnswerAgainstTheLog(t *testing.T) { //nolint:paralleltest // t.Setenv
	later := func(a map[string]any) { delete(a, "index"); a["log_waiting"] = true }
	old := func(a map[string]any) { delete(a, "index"); delete(a, "entry") }

	for name, test := range map[string]receiptCase{ //nolint:paralleltest // t.Setenv
		"fits":      {nil, logVerified, exitOK},
		"waiting":   {answering(later), logNotYet, exitOK},
		"no data":   {answering(old), logNotYet, exitOK},
		"ahead":     {answering(func(a map[string]any) { a["index"] = 999 }), logNotYet, exitOK},
		"other":     {answering(func(a map[string]any) { a["index"] = 1 }), logFailed, exitVerify},
		"signature": {breaking("/log/entries/"), logFailed, exitVerify},
		"proof":     {breaking("/v0/log/proof/"), logFailed, exitVerify},
	} {
		t.Run(name, func(t *testing.T) { publishAnswered(t, test) })
	}
}

func publishAnswered(t *testing.T, test receiptCase) {
	t.Helper()
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	live := ownerHub(t, &off)
	live.KeyRequired, live.Mutate = false, test.mutate

	t.Chdir(off.dir)

	code, out, errText := runCLI(t, cmdPublish, flagArchive, off.archive, flagJSON)

	var reply map[string]any

	err := json.Unmarshal([]byte(out), &reply)
	if err != nil || code != test.code || reply[logCheckKey] != test.state {
		t.Fatalf("code %d, out %q, err %q", code, out, errText)
	}

	path, kept := reply["log_check_file"].(string)
	if kept != (test.code != exitOK) {
		t.Fatalf("file kept %v: %q", kept, errText)
	}

	if test.state == logNotYet && !strings.Contains(errText, "then rtly verify") {
		t.Error(errText)
	}

	if kept {
		keptAnswer(t, path, errText)
	}
}

func keptAnswer(t *testing.T, path, errText string) {
	t.Helper()

	data, err := os.ReadFile(path) //nolint:gosec // the file the test just made
	if err != nil || !strings.Contains(string(data), `"answer"`) ||
		!strings.Contains(errText, "may be live") ||
		!strings.Contains(errText, "security@rattlery.dev") {
		t.Error(err, string(data), errText)
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

func TestPublishSaysTheNextCheckRunOnlyWhenTheHubNamesIt(t *testing.T) {
	t.Parallel()

	for answer, want := range map[string]string{
		`{}`: "",
		`{"check_run_by":"2026-12-28T16:04:00+01:00","newer":1}`: "The next check run starts by about 15:04 UTC.\n",
	} {
		var (
			res hub.Published
			out bytes.Buffer
		)

		err := json.Unmarshal([]byte(answer), &res)
		if err != nil {
			t.Fatal(err)
		}

		sayCheckRun(textEnv(&out, nil), "", res.CheckRunBy)

		if out.String() != want {
			t.Errorf("%s: %q", answer, out.String())
		}
	}
}

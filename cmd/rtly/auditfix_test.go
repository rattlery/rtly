package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const deprecatedLib = `{"deprecated":{"message":"unmaintained"},"versions":[]}`

func advisedLib(t *testing.T, note string) {
	t.Helper()

	served := fetchtest.NewWith(t, "acme", "lib", releasesOf(map[string][]byte{
		ver100: fetchtest.TarWith(t, "a\n"),
	}))
	served.Advisories = noAdvisories
	runHub(t, served)
	mustRun(t, cmdAdd, "github.com/acme/lib")
	served.AddPackage(t, "acme", "lib", map[string][]byte{ver110: fetchtest.TarWith(t, "b\n")})

	served.Advisories = `{"advisories":[{"id":"RTLY-1","name":"github.com/acme/lib",` +
		`"severity":"high","versions":["1.0.0"]}]}`
	served.Package = note
}

//nolint:paralleltest // t.Chdir
func TestAuditFixJSONKeepsFixedOnTheRowItMoved(t *testing.T) {
	advisedLib(t, deprecatedLib)

	code, out, errText := runCLI(t, cmdAudit, flagFix, flagJSON)

	var got struct {
		Findings []map[string]any `json:"findings"`
	}

	err := json.Unmarshal([]byte(out), &got)
	if err != nil || code != exitRefused || len(got.Findings) != 2 {
		t.Fatal(err, code, out, errText)
	}

	if got.Findings[0]["fixed"] != ver110 || got.Findings[1]["fixed"] != nil {
		t.Error(out)
	}
}

type spoilLock struct {
	seen bytes.Buffer
}

func (s *spoilLock) Write(text []byte) (int, error) {
	if strings.HasPrefix(string(text), "Updated") {
		err := os.Remove("rtly.lock")
		if err == nil {
			err = os.Mkdir("rtly.lock", 0o750)
		}

		if err != nil {
			return 0, fmt.Errorf("spoil: %w", err)
		}
	}

	wrote, err := s.seen.Write(text)
	if err != nil {
		return wrote, fmt.Errorf("keep: %w", err)
	}

	return wrote, nil
}

//nolint:paralleltest // t.Chdir
func TestAuditFixKeepsItsResultWhenItCannotCheckAgain(t *testing.T) {
	for note, want := range map[string]int{
		`{"versions":[]}`: exitOK,
		deprecatedLib:     exitRefused,
	} {
		t.Run(note, func(t *testing.T) {
			advisedLib(t, note)

			var out spoilLock

			var errText bytes.Buffer

			code := run(
				context.Background(),
				[]string{cmdAudit, flagFix},
				strings.NewReader(""),
				&out,
				&errText,
			)
			if code != want {
				t.Fatal(code, out.seen.String(), errText.String())
			}

			has(t, out.seen.String(), "Warning: could not check again after the fix")

			if want == exitRefused {
				has(t, errText.String(), "1 of 1 package in rtly.lock with problems")
			}
		})
	}
}

//nolint:paralleltest // t.Chdir
func TestAuditFixNamesTheVersionLeftInTheLock(t *testing.T) {
	advisedLib(t, `{"versions":[]}`)

	err := os.Mkdir("MODULE.bazel", 0o750)
	if err != nil {
		t.Fatal(err)
	}

	code, out, errText := runCLI(t, cmdAudit, flagFix)
	if code != exitRefused {
		t.Fatal(code, out, errText)
	}

	has(t, out, "github.com/acme/lib is at 1.1.0 in rtly.lock, but the update did not finish")
	lacks(t, out, "stays at")

	err = os.Remove("MODULE.bazel")
	if err == nil {
		err = os.WriteFile(
			"MODULE.bazel",
			[]byte(`bazel_dep(name = "acme_lib", version = "1.0.0")`+"\n"),
			0o600,
		)
	}

	if err != nil {
		t.Fatal(err)
	}

	mustRun(t, "lock")

	module, err := os.ReadFile("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}

	has(t, string(module), `version = "1.1.0"`)
}

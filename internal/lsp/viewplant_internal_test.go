package lsp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const guarded = "pub fn low(x: u32) -> u32\n    ensures { result <= 10 }\n{\n" +
	"    if x > 10 {\n        10\n    } else {\n        x\n    }\n}\n"

const (
	cleanReport  = `{"Complete":true}`
	caughtReport = `{"Goals":[{"Statement":"result <= 10"}]}`
)

// plantProject answers each check of the copy by what the copy holds.
func plantProject(t *testing.T, answer func(text string) string) *reviewedProject {
	t.Helper()

	project := reviewedOf(t)
	project.write(t, guarded)
	project.found.can = func(string) Can {
		return Can{Trusted: true, Linux: true, Toolchain: true, Offline: false}
	}
	project.found.run = func(
		ctx context.Context, _, copied string, _ ...string,
	) (json.RawMessage, error) {
		body, err := os.ReadFile(filepath.Join(copied, heldFile)) //nolint:gosec // the copy
		if err != nil {
			return nil, err //nolint:wrapcheck // a test
		}

		return json.RawMessage(answer(string(body))), ctx.Err()
	}

	return project
}

//nolint:paralleltest // t.Setenv
func TestPlantedMistakesAreCheckedOneByOneAndTheProjectStays(t *testing.T) {
	var seen []string

	project := plantProject(t, func(text string) string {
		seen = append(seen, text)

		if text == guarded || strings.Contains(text, "x >= 10") {
			return cleanReport
		}

		return caughtReport
	})
	wants(t, recordPage(t, project.found, project.uri), "Planted mistakes")
	project.run(t, project.found.plant, heldFile+"::low")

	// The unchanged copy, then x > 10 as x >= 10, 10 as 11 twice.
	if len(seen) != 4 {
		t.Fatal(len(seen), "checks")
	}

	wants(t, recordPage(t, project.found, project.uri), "3 of 3 checked",
		"line 4: > made >= | nothing found it", "line 4: 10 made 11 | the check found it")

	body, err := os.ReadFile(project.file)
	if err != nil || string(body) != guarded {
		t.Error("the project was written:", string(body), err)
	}
}

//nolint:paralleltest // t.Setenv
func TestNothingIsPlantedInAProjectThatDoesNotCheckClean(t *testing.T) {
	checks := 0
	project := plantProject(t, func(string) string {
		checks++

		return caughtReport
	})
	project.run(t, project.found.plant, heldFile+"::low")
	wants(t, recordPage(t, project.found, project.uri), notClean)

	if checks != 1 {
		t.Error(checks, "checks")
	}
}

//nolint:paralleltest // t.Setenv
func TestPlantingStopsOnCancel(t *testing.T) {
	checks := 0
	ctx, cancel := context.WithCancel(t.Context())
	project := plantProject(t, func(string) string {
		checks++
		if checks == 2 {
			cancel()
		}

		return cleanReport
	})

	_, err := project.found.plant(ctx, commandFor(t, about(project.uri, heldFile+"::low")))
	if err != nil {
		t.Fatal(err)
	}

	if checks != 2 {
		t.Error(checks, "checks")
	}

	wants(t, recordPage(t, project.found, project.uri), "Stopped before all were checked.")
}

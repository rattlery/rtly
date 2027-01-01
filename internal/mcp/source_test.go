package mcp_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/goals"
)

const gitInit = "init"

const promised = "pub fn abs(x: i64) -> i64\nensures low { result <= x }\n{ x }\n\n" +
	"pub fn twice(x: i64) -> i64 { abs(abs(x)) }\n"

func project(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	writeFile(t, dir, "rattlery.json", `{"name":"github.com/o/twin"}`)
	writeFile(t, dir, "src/lib.rt", promised)

	for _, args := range [][]string{
		{gitInit, "--quiet"},
		{"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-qm", "c"},
	} {
		//nolint:gosec // fixed commands on a folder of the test
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_DIR="+filepath.Join(dir, ".git"), "GIT_WORK_TREE="+dir)

		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
	}

	return dir
}

func writeFile(t *testing.T, dir, name, text string) {
	t.Helper()

	name = filepath.Join(dir, name)

	err := os.MkdirAll(filepath.Dir(name), 0o700)
	if err == nil {
		err = os.WriteFile(name, []byte(text), 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}
}

func TestSourceTools(t *testing.T) {
	t.Parallel()

	dir := project(t)
	session := start(t, newServer("http://127.0.0.1:1", nil))

	for tool, want := range map[string]string{
		"find_definition": "abs  src/lib.rt:1:8",
		"find_uses":       "src/lib.rt:5:",
		"read_contracts":  "states: ensures low { result <= x }",
	} {
		said, failed := call(t, session, tool, map[string]any{dirKey: dir, nameKey: "abs"})
		if failed || !strings.Contains(said, want) ||
			!strings.Contains(said, "read from the source") {
			t.Error(tool, failed, said)
		}
	}

	said, failed := call(t, session, "check_promises", map[string]any{dirKey: dir})
	if failed || !strings.Contains(said, "No promise was dropped") {
		t.Error(failed, said)
	}

	writeFile(
		t,
		dir,
		"src/lib.rt",
		strings.Replace(promised, "ensures low { result <= x }\n", "", 1),
	)

	said, failed = call(t, session, "check_promises", map[string]any{dirKey: dir})
	if failed || !strings.Contains(said, "abs.low: stated before, now missing") {
		t.Error(failed, said)
	}
}

func TestReadGoals(t *testing.T) {
	t.Setenv(fetch.CacheEnv, t.TempDir())

	dir := t.TempDir()
	session := start(t, newServer("http://127.0.0.1:1", nil))

	said, failed := call(t, session, "read_goals", map[string]any{dirKey: dir})
	if !failed || !strings.Contains(said, "rtly check --json") {
		t.Error(failed, said)
	}

	report := goals.Report{
		Left: nil, Nothing: "",
		CheckTimes: nil,
		At: time.Now().
			Add(time.Hour),
		Raw:     "",
		Errors:  nil,
		Tests:   nil,
		Targets: nil,
		Files:   nil,
		Goals: []goals.Goal{{
			File: "src/lib.rt", Function: "abs", Name: "low", Statement: "result <= x", Answer: "",
			Facts: []string{"x < 0"}, Example: nil, Line: 2, Column: 1,
			Mark: goals.Mark{Path: "", Hash: [32]byte{}, Offset: 0},
		}},
		Complete: true, CutOff: false,
	}

	err := goals.Save(dir, &report)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, dir, "src/lib.rt", promised)

	said, failed = call(t, session, "read_goals", map[string]any{dirKey: filepath.Join(dir, "src")})
	if failed || !strings.Contains(said, "src/lib.rt:2:1 abs low: result <= x") ||
		strings.Contains(said, "changed since") {
		t.Error(failed, said)
	}

	report.At = time.Now().Add(-time.Hour)

	err = goals.Save(dir, &report)
	if err != nil {
		t.Fatal(err)
	}

	said, _ = call(t, session, "read_goals", map[string]any{dirKey: dir})
	if !strings.Contains(said, "changed since the check") {
		t.Error(said)
	}
}

func TestReadGoalsSaysWhatChangedBesidesTheSource(t *testing.T) {
	t.Setenv(fetch.CacheEnv, t.TempDir())

	dir := t.TempDir()
	session := start(t, newServer("http://127.0.0.1:1", nil))

	writeFile(t, dir, "src/lib.rt", promised)

	report := goals.Report{
		Left: nil, Nothing: "",
		CheckTimes: nil,
		At: time.Now().
			Add(time.Hour),
		Raw:      "",
		Tests:    nil,
		Targets:  nil,
		Files:    nil,
		Goals:    nil,
		Errors:   []goals.Problem{{File: "src/lib.rt", Code: "", Text: "no", Line: 1, Column: 1}},
		Complete: true, CutOff: false,
	}

	err := goals.Save(dir, &report)
	if err != nil {
		t.Fatal(err)
	}

	changed := func() bool {
		said, _ := call(t, session, "read_goals", map[string]any{dirKey: dir})

		return strings.Contains(said, "changed since the check")
	}

	for _, name := range []string{"rtly.lock", "BUILD.bazel", ".rtly/override.bazelrc"} {
		writeFile(t, dir, name, "changed")

		later := report.At.Add(time.Hour)

		err = os.Chtimes(filepath.Join(dir, name), later, later)
		if err != nil || !changed() {
			t.Fatal(name, err)
		}

		err = os.Remove(filepath.Join(dir, name))
		if err != nil || changed() {
			t.Fatal(name, err)
		}
	}

	err = os.Remove(filepath.Join(dir, "src", "lib.rt"))
	if err != nil || !changed() {
		t.Error("a deleted file is not told", err)
	}
}

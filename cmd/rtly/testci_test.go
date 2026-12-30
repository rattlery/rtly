package main

import (
	"os"
	"strings"
	"testing"
)

func TestInitCITestWorkflowStaysDeleted(t *testing.T) { //nolint:paralleltest // t.Chdir
	hubProject(t)
	git(t, "init", "-q")
	git(t, "config", "remote.origin.url", "git@github.com:acme/gizmos.git")

	_ = os.Remove("rattlery.json") //nolint:errcheck // the origin names the package

	code, out, errText := runCLI(t, cmdInit, flagCI, "--version", ver100, "--license", "MIT")
	if code != exitOK || !strings.Contains(out, "rtly-test.yml: it runs the tests") ||
		!strings.Contains(out, "you can delete the file") {
		t.Fatal(code, out, errText)
	}

	err := os.Remove(".github/workflows/rtly-test.yml")
	if err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{flagCI}, {flagCI, flagUpdateCI}} {
		code, out, errText = runCLI(t, append([]string{cmdInit}, args...)...)
		if code != exitOK || strings.Contains(out, "rtly-test") {
			t.Fatal(args, code, out, errText)
		}
	}

	askForTheTestWorkflow(t)
}

func askForTheTestWorkflow(t *testing.T) {
	t.Helper()

	code, out, errText := runCLI(t, cmdInit, flagCI, flagTest)
	if code != exitOK || !strings.Contains(out, "rtly-test.yml: it runs the tests") {
		t.Fatal(code, out, errText)
	}

	code, out, errText = runCLI(t, cmdInit, flagTest)
	if code != exitOK || !strings.Contains(out, "already runs the tests") {
		t.Fatal(code, out, errText)
	}
}

func TestInitCINoTestWorkflowOnAFailure(t *testing.T) { //nolint:paralleltest // t.Chdir
	hubProject(t)
	git(t, "init", "-q")
	git(t, "config", "remote.origin.url", "git@github.com:acme/gizmos.git")

	_ = os.Remove("rattlery.json") //nolint:errcheck // the origin names the package

	err := os.MkdirAll(".github/workflows", 0o750)
	if err == nil {
		err = os.WriteFile(".github/workflows/rattlery.yml", []byte("mine\n"), 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}

	_, out, errText := runCLI(t, cmdInit, flagCI, "--version", ver100, "--license", "MIT")

	_, err = os.Stat(".github/workflows/rtly-test.yml")
	if !os.IsNotExist(err) || strings.Contains(out, "rtly-test") {
		t.Fatal(err, out, errText)
	}
}

func TestInitCITestLeavesAnEditedPublishFileAlone(t *testing.T) { //nolint:paralleltest // t.Chdir
	body := "steps:\n  - uses: rattlery/action@main\n  - run: rtly publish --yes # mine\n"
	publishedBy(t, ".github/workflows/rattlery.yml", body)

	code, out, errText := runCLI(
		t,
		cmdInit,
		flagCI,
		flagTest,
		"--version",
		ver100,
		"--license",
		"MIT",
	)
	if code != exitOK || !strings.Contains(out, "rtly-test.yml: it runs the tests") {
		t.Fatal(code, out, errText)
	}

	got, err := os.ReadFile(".github/workflows/rattlery.yml")
	if err != nil || string(got) != body {
		t.Fatal(err, string(got))
	}
}

func TestInitCIWritesNoSecondPublishFile(t *testing.T) { //nolint:paralleltest // t.Chdir
	publishedBy(t, ".github/workflows/release.yaml",
		"steps:\n  - uses: rattlery/action@v0.10.0\n    with: {publish: true}\n")

	code, out, errText := runCLI(t, cmdInit, flagCI, "--version", ver100, "--license", "MIT")
	if code != exitOK || !strings.Contains(out, "release.yaml already publishes") ||
		!strings.Contains(out, "rtly-test.yml: it runs the tests") {
		t.Fatal(code, out, errText)
	}

	_, err := os.Stat(".github/workflows/rattlery.yml")
	if !os.IsNotExist(err) {
		t.Fatal(err)
	}

	askAgainAfterDeleting(t)
}

func askAgainAfterDeleting(t *testing.T) {
	t.Helper()

	err := os.Remove(".github/workflows/rtly-test.yml")
	if err != nil {
		t.Fatal(err)
	}

	code, out, errText := runCLI(t, cmdInit, flagUpdateCI)
	if code != exitOK || strings.Contains(out, "rtly-test") {
		t.Fatal(code, out, errText)
	}
}

func publishedBy(t *testing.T, name, body string) {
	t.Helper()
	hubProject(t)
	git(t, "init", "-q")
	git(t, "config", "remote.origin.url", "git@github.com:acme/gizmos.git")

	_ = os.Remove("rattlery.json") //nolint:errcheck // the origin names the package

	err := os.MkdirAll(".github/workflows", 0o750)
	if err == nil {
		err = os.WriteFile(name, []byte(body), 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}
}

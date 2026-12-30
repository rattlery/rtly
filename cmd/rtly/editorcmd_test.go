package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// answersAfter saves a setting of its own before it says yes, as a person may while asked.
type answersAfter struct {
	save   func()
	answer *strings.Reader
}

func (a *answersAfter) Read(into []byte) (int, error) {
	a.save()

	return a.answer.Read(into) //nolint:wrapcheck // the reader's own
}

//nolint:paralleltest // replaces globals
func TestEditorSetupKeepsWhatIsSavedWhileAsked(t *testing.T) {
	dir := t.TempDir()
	oldHome, oldPrompt := thisHome, mayPrompt
	thisHome, mayPrompt = homeIn(dir), func(env) bool { return true }

	t.Cleanup(func() { thisHome, mayPrompt = oldHome, oldPrompt })

	settings := filepath.Join(dir, ".config", "zed", "settings.json")
	stdin := &answersAfter{answer: strings.NewReader("y\n"), save: func() {
		err := os.MkdirAll(filepath.Dir(settings), 0o700)
		if err == nil {
			err = os.WriteFile(settings, []byte(`{"theme": "One"}`), 0o600)
		}

		if err != nil {
			t.Error(err)
		}
	}}

	var said bytes.Buffer

	code := run(context.Background(), []string{"editor", "setup", "zed"}, stdin, &said, &said)

	got, err := os.ReadFile(settings) //nolint:gosec // a file of the test
	if code != 0 || err != nil || !strings.Contains(string(got), "theme") ||
		!strings.Contains(string(got), "rtly") {
		t.Error(code, err, string(got), said.String())
	}
}

func TestEditorSetup(t *testing.T) { //nolint:paralleltest // replaces the home of the process
	old := thisHome
	thisHome = homeIn(t.TempDir())

	t.Cleanup(func() { thisHome = old })

	for _, step := range []struct {
		args, want string
		code       int
	}{
		{"editor setup", "takes one of nvim", exitUsage},
		{"editor setup zed --dry-run", "Nothing was written.", 0},
		{"editor setup zed", "Add --yes to write it.", 0},
		{"editor setup zed --yes", "zed has the setting now, but will not start rtly without", 0},
		{"editor setup zed --yes", "zed has the setting already, but will not start rtly without", 0},
		{"editor setup helix --yes", "helix is set up.", 0},
	} {
		var said bytes.Buffer

		code := run(
			context.Background(),
			strings.Fields(step.args),
			strings.NewReader(""),
			&said,
			&said,
		)
		if code != step.code || !strings.Contains(said.String(), step.want) {
			t.Error(step.args, code, said.String())
		}
	}
}

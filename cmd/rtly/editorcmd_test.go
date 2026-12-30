package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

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

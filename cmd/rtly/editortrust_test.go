package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ownConfigHome points the config folder of every system at base.
func ownConfigHome(t *testing.T, base string) {
	t.Helper()

	for _, name := range []string{"AppData", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(name, base)
	}
}

func TestEditorTrust(t *testing.T) {
	ownConfigHome(t, t.TempDir())

	base := t.TempDir()
	inside := filepath.Join(base, appDir, "src")

	err := os.MkdirAll(inside, 0o700)
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(filepath.Join(base, appDir))

	for _, step := range []struct {
		args, want string
		code       int
	}{
		{"editor trusted", "No folder is trusted.", 0},
		{"editor trust", "run `rtly editor untrust` in that folder", 0},
		{"editor trust .", "is already trusted.", 0},
		{"editor trusted", appDir, 0},
		{"editor untrust src", "is still trusted through", exitRefused},
		{"editor untrust", "is no longer trusted.", 0},
		{"editor untrust", "was not trusted.", 0},
		{"editor trust missing", "trust missing", exitRefused},
		{"editor trust a b", "was given too much", exitUsage},
		{"editor trusted a", "was given too much", exitUsage},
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

//nolint:paralleltest // replaces the home of the process
func TestEditorSetupTrustsNothingAndNamesTheCommand(t *testing.T) {
	old := thisHome
	thisHome = homeIn(t.TempDir())

	t.Cleanup(func() { thisHome = old })

	home := t.TempDir()
	ownConfigHome(t, home)

	var said bytes.Buffer

	code := run(context.Background(), []string{"editor", "setup", "helix", "--yes"},
		strings.NewReader(""), &said, &said)
	_, err := os.Stat(filepath.Join(home, "rtly", "trusted-folders.json"))

	if code != 0 || !strings.Contains(said.String(), "run `rtly editor trust` in its folder") ||
		!os.IsNotExist(err) {
		t.Error(code, err, said.String())
	}
}

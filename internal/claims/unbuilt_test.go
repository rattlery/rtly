package claims_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestAProgramOnPathIsNamedWhenBazelFindsNoCompiler(t *testing.T) {
	name := "antt"
	if runtime.GOOS == windowsOS {
		name += ".exe"
	}

	dir, home, project := t.TempDir(), t.TempDir(), t.TempDir()

	for path, body := range map[string]string{
		filepath.Join(dir, name):               "program",
		filepath.Join(project, "MODULE.bazel"): "bazel_dep(name = \"rattle\")\n",
	} {
		err := os.WriteFile(path, []byte(body), 0o700) //nolint:gosec // a program
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("RATTLE_HOME", "")
	t.Setenv("PATH", dir)

	_, err := claims.ProjectFlags(project)
	if !errors.Is(err, claims.ErrNoToolchain) || !strings.Contains(err.Error(), "set RATTLE_HOME") {
		t.Errorf("with a program on PATH: %v", err)
	}

	t.Setenv("PATH", "")

	_, err = claims.ProjectFlags(project)
	if !errors.Is(err, claims.ErrNoToolchain) || strings.Contains(err.Error(), "set RATTLE_HOME") {
		t.Errorf("without one: %v", err)
	}
}

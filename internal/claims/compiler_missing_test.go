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

const windowsOS = "windows"

func TestMissingCCompilerIsExplained(t *testing.T) {
	dir := t.TempDir()
	name, body := "bazel", "#!/bin/sh\necho 'Auto-Configuration Error: Cannot find gcc or CC'\nexit 1\n"

	if runtime.GOOS == windowsOS {
		name, body = "bazel.bat", "@echo Auto-Configuration Error: Cannot find gcc or CC\r\n@exit /b 1\r\n"
	}

	err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700) //nolint:gosec // a program
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir)

	err = claims.ExecBazel(t.Context(), dir, "build", "//:a")
	if !errors.Is(err, claims.ErrBuild) ||
		!strings.HasPrefix(err.Error(), "Rattle builds need a C compiler") {
		t.Errorf("err = %v", err)
	}
}

func TestMissingToolchainPackageNamesTheUpdate(t *testing.T) {
	if runtime.GOOS == windowsOS {
		t.Skip("Rattle builds run on Linux")
	}

	dir := t.TempDir()
	body := "#!/bin/sh\necho \"ERROR: no such package '@@rattle+//compiler': BUILD file not found\"\nexit 1\n"

	program := filepath.Join(dir, "bazel")

	err := os.WriteFile(program, []byte(body), 0o700) //nolint:gosec // a program
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", dir)

	err = claims.ExecBazel(t.Context(), dir, "build", "//:a")
	if !errors.Is(err, claims.ErrBuild) ||
		!strings.Contains(err.Error(), "rtly toolchain install") {
		t.Errorf("err = %v", err)
	}
}

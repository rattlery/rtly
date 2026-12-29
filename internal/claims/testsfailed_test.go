package claims_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

// fakeBazel puts a bazel on PATH that sums up one failed test and ends with exit.
func fakeBazel(t *testing.T, exit string) {
	t.Helper()

	const line = "//semver:semver_test   FAILED in 0.1s"

	name, body := "bazel", "#!/bin/sh\necho '"+line+"'\nexit "+exit+"\n"
	if runtime.GOOS == windowsOS {
		name, body = "bazel.bat", "@echo "+line+"\r\n@exit /b "+exit+"\r\n"
	}

	bin := t.TempDir()

	err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o700) //nolint:gosec // a program
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin)
}

func TestFailedTestsWarnAndStillClaim(t *testing.T) { //nolint:paralleltest // t.Setenv
	fakeBazel(t, "3")

	got, err := claims.GatherBazel(t.Context(), workspace(t, buildFile), claims.ExecBazel)
	if err != nil || len(got.Claims) == 0 ||
		!slices.Equal(got.TestsFailed, []string{"//semver:semver_test"}) {
		t.Fatalf("%v: %s %q", err, got.Claims, got.TestsFailed)
	}
}

func TestFailedBuildStops(t *testing.T) { //nolint:paralleltest // t.Setenv
	fakeBazel(t, "1")

	got, err := claims.GatherBazel(t.Context(), workspace(t, buildFile), claims.ExecBazel)
	if !errors.Is(err, claims.ErrBuild) || got.Claims != nil {
		t.Fatalf("%v: %s", err, got.Claims)
	}
}

func TestTestsFailedNames(t *testing.T) {
	t.Parallel()

	out := "FAIL: //a:one (Exit 1) (see /x/test.log)\nTIMEOUT: //a:two (see /x/test.log)\n" +
		"//a:one    (cached) FAILED in 0.1s\r\n//a:two    TIMEOUT in 60.0s\n" +
		"//a:three  PASSED in 0.1s\nFLAKY: //a:three (Exit 1) (see /x/test.log)\n"

	if got := claims.TestsFailed(3, out); !slices.Equal(got, []string{"//a:one", "//a:two"}) {
		t.Errorf("names = %q", got)
	}

	if got := claims.TestsFailed(1, out); got != nil {
		t.Errorf("exit 1 named %q", got)
	}
}

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
)

func TestRunPassesOnTheProgramsExitCode(t *testing.T) {
	t.Parallel()

	const helper, code = "RTLY_TEST_START", 7

	if os.Getenv(helper) != "" {
		err := start(context.Background(), "/bin/sh", "sh", []string{"-c", "exit 7"}, os.Environ())
		t.Fatal(err)
	}

	_, err := os.Stat("/bin/sh")
	if err != nil {
		t.Skip("no /bin/sh here")
	}

	//nolint:gosec // this test binary
	again := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")

	again.Env = append(os.Environ(), helper+"=1")

	exit, ok := errors.AsType[*exec.ExitError](again.Run())
	if !ok || exit.ExitCode() != code {
		t.Fatal(exit)
	}
}

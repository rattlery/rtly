package main

import "testing"

func TestToolchainNeedsInstall(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{cmdToolchain},
		{cmdToolchain, "remove"},
		{cmdToolchain, "install", "1.0.0"},
		{cmdToolchain, "install", "--json", "x"},
		{cmdToolchain, "pin"},
		{cmdToolchain, "pin", "a b"},
		{cmdToolchain, "pin", "a", "b"},
	} {
		code, _, stderr := runCLI(t, args...)
		if code != exitUsage || stderr == "" {
			t.Fatalf("%v: exit %d, %q", args, code, stderr)
		}
	}
}

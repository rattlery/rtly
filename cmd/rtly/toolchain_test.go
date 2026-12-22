package main

import "testing"

const pinCmd = "pin"

func TestToolchainNeedsInstall(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{cmdToolchain},
		{cmdToolchain, "remove"},
		{cmdToolchain, wordInstall, "1.0.0"},
		{cmdToolchain, "install", "--json", "x"},
		{cmdToolchain, pinCmd},
		{cmdToolchain, pinCmd, "a b"},
		{cmdToolchain, pinCmd, "a", "b"},
		{cmdToolchain, pinCmd, "3237c1496bb7"},
	} {
		code, _, stderr := runCLI(t, args...)
		if code != exitUsage || stderr == "" {
			t.Fatalf("%v: exit %d, %q", args, code, stderr)
		}
	}
}

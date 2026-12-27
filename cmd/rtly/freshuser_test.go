package main

import "testing"

func TestHelpAddSaysDevNeedsNoTo(t *testing.T) {
	t.Parallel()

	_, out, _ := runCLI(t, cmdHelp, cmdAdd)
	lacks(t, out, "--dev needs --to")
	has(t, out, "only --to")
}

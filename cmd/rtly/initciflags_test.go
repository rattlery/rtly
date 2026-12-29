package main

import "testing"

func TestInitCIListsOnlyTheMissingFlags(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	mustRun(t, "new", "myapp")
	t.Chdir("myapp")

	_, _, errText := runCLI(t, cmdInit, "--ci")

	has(t, errText, "--license")
	lacks(t, errText, "x86-64 Linux")
	lacks(t, errText, "writes the file")
}

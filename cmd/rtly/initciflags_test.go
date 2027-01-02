package main

import (
	"maps"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestInitNamesABadValueBeforeCIWork(t *testing.T) { //nolint:paralleltest // t.Chdir
	toolchainHub(t)

	for _, args := range [][]string{
		{flagCI, flagToolchain, movedSum, flagLicense, "NOPE"},
		{flagUpdateCI, flagVersion, "banana"},
	} {
		code, out, errText := runCLI(t, append([]string{cmdInit, flagName, anyName}, args...)...)
		if code == exitOK || out != "" {
			t.Fatal(args, code, out, errText)
		}

		has(t, errText, args[len(args)-2]+" is not valid: ")
	}
}

func TestMoveNamesABadValueBeforeItWrites(t *testing.T) {
	top := movedRepo(
		t,
		map[string]string{initman.MaracaFile: bareSeedFile, srcLib: libRT},
	)
	t.Chdir(top)

	before := tree(t, top)

	for _, args := range [][]string{{cmdInit}, {cmdInit, flagCI}} {
		code, out, errText := runCLI(t, append(args, flagLicense, "NOPE")...)
		if code == exitOK || !maps.Equal(before, tree(t, top)) {
			t.Fatal(args, code, out, errText)
		}

		has(t, errText, flagLicense+" is not valid: ")
	}
}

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

package main

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestRunAndClaimsDoNotSendAUserToPublish(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, moduleFile, "module(name = \"app\")\n")
	writeFile(t, buildBazel, "rattle_binary(name = \"a\")\n")

	for _, command := range []string{cmdRun, cmdBuild} {
		out := rtlyIn(windowsHost(), t, exitUnsupported, command)
		has(t, out, "build it in WSL 2, a Linux VM or a CI job. rtly init --ci is for publishing")
		lacks(t, out, "workflow")
	}
}

func TestInitHelpListsTheExitItEndsWithHere(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("RTLY_HUB", deadAddress)
	writeFile(t, moduleFile, "module(name = \"app\")\n")

	rtlyIn(windowsHost(), t, exitUnsupported, cmdInit, "--name", anyName,
		"--description", "A library.", "--license", "NOPE",
		flagToolchain, "sha256:"+strings.Repeat("a", 64))
	has(t, rtlyIn(windowsHost(), t, exitOK, cmdHelp, cmdInit), "\n  5  publishing is not possible")
}

func TestInitWithoutAHubAsksToRunAgainOnline(t *testing.T) {
	if hostCanPublish(context.Background()) {
		t.Skip("this machine can hold a toolchain")
	}

	toolchainHub(t)
	t.Setenv("RTLY_HUB", deadAddress)

	code, out, errOut := runCLI(t, cmdInit, "--name", anyName,
		"--description", "A library.", "--license", "MIT")
	if code != exitRefused {
		t.Fatal(code, out, errOut)
	}

	has(t, errOut, "rtly needs the hub once to pick a toolchain. Run it again online")
	lacks(t, out+errOut, "publish from CI")
}

func TestInitCIWithoutARemoteKeepsTheFlag(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("RTLY_HUB", deadAddress)
	writeFile(t, moduleFile, "module(name = \"app\")\n")

	_, out, errOut := runCLI(t, cmdInit, flagCI)
	has(t, out+errOut, "run rtly init --ci --name ")

	_, err := os.Stat("rattlery.json")
	if err == nil {
		t.Error("a project without a name got rattlery.json")
	}
}

func TestDocsOfflineNamesDocsAsTheWayOn(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)

	code, _, errOut := runCLI(t, cmdDocs, libName, flagOffline)
	if code != exitNetwork {
		t.Fatal(code, errOut)
	}

	has(t, errOut, "Once online, run: rtly docs ")
}

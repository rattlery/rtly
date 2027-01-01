package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const verbBuild = "build"

func TestOfflineAddAndVerifyAskNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := signedHub(t, fetchtest.Tar(t))
	runHub(t, served)
	mustRun(t, cmdAdd, "github.com/acme/app")
	mustRun(t, cmdVerify)
	fetchtest.Down(served.Server)

	code, out, errOut := runCLI(t, cmdVerify, flagOffline)
	if code != 0 {
		t.Fatal(code, out, errOut)
	}

	has(t, errOut, "offline, not asked: newer log state, disputes")
	lacks(t, errOut, "offline, not checked: the")

	if os.Getenv(agent.OfflineEnv) != "" {
		t.Fatal("--offline outlived its run")
	}
}

//nolint:paralleltest // t.Chdir
func TestOfflineVerifyNamesBazelAsAllItSkippedInABazelProject(t *testing.T) {
	served := signedHub(t, fetchtest.Tar(t))
	runHub(t, served)
	writeFile(t, "MODULE.bazel", "module(name = \"mine\")\n")
	mustRun(t, cmdAdd, "github.com/acme/app")
	mustRun(t, cmdVerify)
	fetchtest.Down(served.Server)

	code, out, errOut := runCLI(t, cmdVerify, flagOffline)
	if code != exitNetwork {
		t.Fatal(code, out, errOut)
	}

	has(t, errOut, "packages: what Bazel downloads. Not asked either")
	lacks(t, errOut, "log proofs")
	lacks(t, errOut, "signatures")
}

func TestOfflineBumpAsksNothing(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "rattlery.json", `{"name": "github.com/acme/app", "version": "1.0.0"}`)

	code, out, errOut := runCLI(t, cmdBump, bumpPatch, flagOffline)
	if code != 0 {
		t.Fatal(code, out, errOut)
	}

	has(t, out, "1.0.1")
}

func TestOfflineFetchAndAddFromTheCache(t *testing.T) {
	served := signedHub(t, fetchtest.Tar(t))
	runHub(t, served)
	mustRun(t, cmdAdd, "github.com/acme/app")
	fetchtest.Down(served.Server)
	t.Setenv(agent.OfflineEnv, "1")

	err := os.RemoveAll(".rtly")
	if err != nil {
		t.Fatal(err)
	}

	code, out, errOut := runCLI(t, cmdAdd, "github.com/acme/app")
	if code != 0 {
		t.Fatal(code, out, errOut)
	}

	has(
		t,
		out,
		"comes from the local cache",
		"com/acme/app@1.0.0: proved by publisher, re-check not looked up (signed)",
	)
	lacks(t, out, "rtly audit")

	err = os.RemoveAll(".rtly/pkgs")
	if err != nil {
		t.Fatal(err)
	}

	mustRun(t, cmdFetch)
}

func TestOfflineStopsWhereTheCacheCannotAnswer(t *testing.T) {
	served := signedHub(t, fetchtest.Tar(t))
	runHub(t, served)
	mustRun(t, cmdAdd, "github.com/acme/app")
	fetchtest.Down(served.Server)
	t.Setenv(agent.OfflineEnv, "1")

	empty := os.Getenv("RTLY_CACHE")

	t.Setenv("RTLY_CACHE", t.TempDir())

	code, out, errOut := runCLI(t, cmdVerify, flagJSON)
	if code != exitNetwork {
		t.Fatal(code, out, errOut)
	}

	has(t, out, `"verified": 0`, `"unchecked": 1`)
	t.Setenv("RTLY_CACHE", empty)
	t.Setenv(agent.OfflineEnv, "no")

	code, _, errOut = runCLI(t, cmdVerify)
	if code != exitNetwork {
		t.Fatal(code, errOut)
	}

	lacks(t, errOut, "offline")
	t.Setenv(agent.OfflineEnv, "1")

	proofs := filepath.Join(os.Getenv("RTLY_CACHE"), "proof")

	err := os.RemoveAll(proofs) //nolint:gosec // a test folder
	if err != nil {
		t.Fatal(err)
	}

	code, _, errOut = runCLI(t, cmdAdd, "github.com/acme/app")
	if code != exitNetwork {
		t.Fatal(code, errOut)
	}

	has(t, errOut, "Once online, run: rtly add github.com/acme/app")

	for _, args := range [][]string{{cmdOutdated}, {cmdAudit, flagOffline}} {
		code, _, errOut = runCLI(t, args...)
		if code != exitNetwork {
			t.Fatal(args, code, errOut)
		}

		has(t, errOut, "needs the network")
	}
}

func TestOfflineBazelDownloadsNothing(t *testing.T) {
	const target = "//:x"

	bin := t.TempDir()

	name, fake := "bazel", "#!/bin/sh\nexit 1\n"
	if runtime.GOOS == osWindows {
		name, fake = "bazel.bat", "@exit /b 1\r\n"
	}

	err := os.WriteFile(filepath.Join(bin, name), []byte(fake), 0o700) //nolint:gosec // a fake
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin)

	for _, off := range []string{"no", "off", "0", "false", ""} {
		t.Setenv(agent.OfflineEnv, off)

		cmd, cmdErr := bazelCommand(context.Background(), "base", ".", []string{verbBuild, target})
		if cmdErr != nil || strings.Contains(strings.Join(cmd.Args, " "), "downloader_config") {
			t.Fatal(off, cmd, cmdErr)
		}
	}

	t.Setenv(agent.OfflineEnv, "yes")

	base := filepath.Join(t.TempDir(), "base")

	cmd, err := bazelCommand(context.Background(), base, ".", []string{verbBuild, target})
	if err != nil || !strings.Contains(strings.Join(cmd.Args, " "), "build --downloader_config=") {
		t.Fatal(cmd, err)
	}

	err = streamBazel(context.Background(), base, ".", []string{verbBuild, target})
	if err == nil || !strings.Contains(err.Error(), "run the same rtly command once online") {
		t.Fatal(err)
	}
}

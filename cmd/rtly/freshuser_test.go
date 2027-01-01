package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

const libWord = "lib"

func TestAShortNameIsReadFromTheProjectLockFromASubfolder(
	t *testing.T,
) {
	replyHub(t, `{"packages":[],"total":0}`)
	writeFile(t, "MODULE.bazel", "module(name = \"app\")\n")
	writeFile(t, "rtly.lock", lockedLib)

	err := os.Mkdir("sub", 0o700)
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(filepath.Join(".", "sub"))

	_, _, errText := runCLI(t, cmdInfo, libWord)
	has(t, errText, "taking lib as "+libName+", from rtly.lock")
}

func TestInfoThatCannotReachTheHubShowsWhatItHasAndFails(t *testing.T) {
	served := oneHub(t)
	busyFor(t, served, "/never", "0", 0)
	mustRun(t, cmdInfo, libName)

	front := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(front.Close)
	t.Setenv("RTLY_HUB", front.URL)

	code, out, errText := runCLI(t, cmdInfo, libName)
	if code != exitNetwork {
		t.Fatal(code, out, errText)
	}

	has(t, out, libName)
	has(t, errText, "not everything was read")

	code, out, errText = runCLI(t, cmdInfo, libName, "--offline")
	if code != exitOK {
		t.Fatal(code, out, errText)
	}
}

func TestTreeVerifyAndWhyAgreeOnAFolderWithoutALock(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, args := range [][]string{
		{cmdTree}, {cmdTree, flagJSON}, {cmdVerify}, {cmdWhy, libWord},
	} {
		code, out, errText := runCLI(t, args...)
		if code != exitUsage {
			t.Error(args, code, out, errText)
		}
	}
}

func TestAPackageNotFoundNamesTheSearchToRun(t *testing.T) { //nolint:paralleltest // env
	ciHub(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })

	_, _, errText := runCLI(t, cmdAdd, "github.com/foo/nope")
	has(t, errText, "run: rtly search nope")
}

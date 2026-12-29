package main

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/zalando/go-keyring"
)

const libTest = "//:lib_test"

const libWithTest = "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\", \"rattle_test\")\n" +
	"rattle_library(name = \"lib\")\nrattle_test(name = \"lib_test\", crate = \":lib\")\n"

func TestRecheckSaysHeldAndNamesTestsThatDidNotPass(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := recheckFiles(t, bazelClaims, map[string]string{
		buildBazel: libWithTest,
		fakeFile:   "testsfail",
	}, recheck.Property{Name: memorySafe, Proved: true})

	const open = "Every proof of library lib passed. These tests did not pass: //:lib_test\n"

	if err != nil || !strings.Contains(out, "reproduced "+statusProof) ||
		!strings.Contains(out, open) {
		t.Fatalf("%v: %q", err, out)
	}
}

func failingBazel(t *testing.T, exit string) {
	t.Helper()

	const line = "//:lib_test   FAILED in 0.1s"

	bin := buildPrograms(t)

	name, body := bazelName, "#!/bin/sh\necho '"+line+"'\nexit "+exit+"\n"
	if runtime.GOOS == osWindows {
		name, body = "bazel.bat", "@echo "+line+"\r\n@exit /b "+exit+"\r\n"

		// bazel.exe would be found before bazel.bat.
		exe := filepath.Join(bin, "bazel.exe")

		err := os.Remove(exe)
		if err != nil {
			t.Fatal(err)
		}
	}

	program := filepath.Join(bin, name)
	put(t, program, body)

	err := os.Chmod(program, 0o700) //nolint:gosec // a program
	if err != nil {
		t.Fatal(err)
	}
}

// asCI makes this a GitHub Actions run, with a hub in front of base that takes its token.
func asCI(t *testing.T, base string) string {
	t.Helper()

	target, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}

	proxy := httputil.NewSingleHostReverseProxy(target)
	front := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case tokenPath:
			reply(t, resp, `{"value":"jwt"}`)
		case oidcPath:
			reply(t, resp, `{"pass":"p1","login":"bot"}`)
		default:
			proxy.ServeHTTP(resp, req)
		}
	}))
	t.Cleanup(front.Close)

	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", front.URL+tokenPath)
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")

	return front.URL
}

func direct(_ *testing.T, base string) string { return base }

func publishTested(
	t *testing.T,
	exit string,
	via func(*testing.T, string) string,
) (*fetchtest.Hub, string, error) {
	t.Helper()

	keyring.MockInit()

	live := fetchtest.New(t, ownerName, libName, map[string][]byte{ver100: fetchtest.Tar(t)})
	runHub(t, live)
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	err := keep.Default(live.Server.URL).Save(keep.Entry{Pass: "p1", Login: ownerName})
	if err != nil {
		t.Fatal(err)
	}

	t.Chdir(t.TempDir())
	fakeRattle(t)
	put(t, "MODULE.bazel", "module(name = \"widgets\")\nbazel_dep(name = \"rattle\")\n")
	put(t, "BUILD.bazel", libWithTest)
	put(t, "src/lib.rt", "fn f() {}\n")
	put(t, "README.md", "a library\n")
	put(t, "rattlery.json", manifestText(t, acmeWidgets, packedVersion))
	failingBazel(t, exit)

	base := via(t, live.Server.URL)

	var out, errs bytes.Buffer

	deps := env{
		stdin: strings.NewReader(""), stdout: &out, errlog: log.New(&errs, "", 0), progress: nil,
		client: &hub.Client{Base: base, HTTP: live.Server.Client()}, canPublish: true,
	}

	err = publishCmd(context.Background(), deps, []string{flagYes})

	return live, out.String() + errs.String(), err
}

func TestPublishGoesOnWhenOnlyTestsFail(t *testing.T) { //nolint:paralleltest // t.Chdir
	live, out, err := publishTested(t, "3", direct)

	const want = "Warning: Every proof passed. These tests did not pass: //:lib_test. Publishing goes on. " +
		"The package page will show them as unevaluated if they fail there too."
	if err != nil || len(live.Uploads) != 1 || !strings.Contains(out, want) {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestPublishStopsWhenTheBuildFails(t *testing.T) { //nolint:paralleltest // t.Chdir
	live, out, err := publishTested(t, "1", direct)
	if err == nil || len(live.Uploads) != 0 || strings.Contains(out, "Publishing goes on") {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestCIPublishShowsTestsThatDidNotPass(t *testing.T) {
	summary := filepath.Join(t.TempDir(), "summary")
	t.Setenv("GITHUB_STEP_SUMMARY", summary)

	live, out, err := publishTested(t, "3", asCI)
	written, readErr := os.ReadFile(summary) //nolint:gosec // a temp file

	const want = "Every proof passed. These tests did not pass: //:lib_test. Publishing goes on."
	if err != nil || readErr != nil || len(live.Uploads) != 1 ||
		!strings.Contains(
			out,
			"::warning::"+want,
		) || !strings.Contains(string(written), "- Warning: "+want) {
		t.Fatalf("%v %v: log %q, summary %q", err, readErr, out, written)
	}
}

func TestRecheckJSONListsTestsThatDidNotPass(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer

	got := map[string]any{}
	sayTestsOpen(replyInto(&out, got), []libraryRun{
		{name: libName, outcome: held, statuses: nil, why: nil, tests: []string{libTest}},
	})

	if failed, ok := got["tests_failed"].([]string); !ok ||
		!slices.Equal(failed, []string{libTest}) {
		t.Fatalf("%v", got)
	}
}

func TestOpenTestsKeepTheReCheckedTier(t *testing.T) {
	t.Parallel()

	open := &hubRecheck{ //nolint:exhaustruct_v5 // only the verdict counts
		Status: recheckDone, Proved: 1, Total: 1, Tests: []string{libTest},
	}

	for via, proof := range map[string]string{viaCI: wordPublisher, viaImport: wordImported} {
		got := standingOf(tierProved, via, open)
		if got.Recheck != "Re-checked: tests unevaluated" || got.Proof != proof ||
			shownTier("ci-built", got) != fetch.TierRechecked {
			t.Errorf("%s = %+v, tier %q", via, got, shownTier("ci-built", got))
		}
	}
}

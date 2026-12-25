package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/toolchain"
)

const bare = "semver"

func replyHub(t *testing.T, search string) {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path != searchPath {
			resp.WriteHeader(http.StatusNotFound)

			return
		}

		_, err := io.WriteString(resp, search)
		if err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("RTLY_HUB", srv.URL)
	t.Setenv("RTLY_CACHE", t.TempDir())
	t.Chdir(t.TempDir())
}

func TestToolchainIsInstalledNotAdded(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := fetchtest.New(t, "github.com/rattlery", "rattle-toolchain",
		map[string][]byte{ver100: fetchtest.Tar(t)})
	runHub(t, served)

	out := mustRun(t, cmdInfo, toolchain.Package)
	has(t, out, "\nAdd it: rtly toolchain install\n")

	client, err := fetch.New("http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}

	var said strings.Builder

	row := fetch.Result{Name: toolchain.Package} //nolint:exhaustruct_v5 // a name is enough
	deps := testEnv(&said)
	deps.canPublish = true
	reportAdded(t.Context(), deps, client, []fetch.Result{row}, lock.File{Packages: nil})
	has(t, said.String(),
		"This does not install rattle and antt. For those, run: rtly toolchain install\n")
}

func TestSearchTakesTheSuggestionOfTheHub(t *testing.T) { //nolint:paralleltest // t.Chdir
	replyHub(t, `{"did_you_mean":"github.com/rattlery/json","packages":[],"total":0}`)

	has(t, mustRun(t, cmdSearch, "jsno"), "Did you mean github.com/rattlery/json?\n")
}

func TestAVersionMayStartWithV(t *testing.T) {
	t.Parallel()

	for typed, want := range map[string]string{
		"add github.com/a/b@v0.3.1":         "add github.com/a/b@0.3.1",
		"add github.com/a/b@^v1.2":          "add github.com/a/b@^1.2",
		"add github.com/a/b@>=v1.0,<v2":     "add github.com/a/b@>=1.0,<2",
		"diff github.com/a/b v0.3.0 v0.3.1": "diff github.com/a/b 0.3.0 0.3.1",
		"toolchain pin v0.1.1":              "toolchain pin 0.1.1",
		"pack --version v1.2.0":             "pack --version 1.2.0",
		"override github.com/a/b ../dir@v1": "override github.com/a/b ../dir@v1",
		"run github.com/a/b -- x@v1.0.0":    "run github.com/a/b -- x@v1.0.0",
		"search v1.2.3":                     "search v1.2.3",
	} {
		got := strings.Join(plainVersions(strings.Fields(typed)), " ")
		if got != want {
			t.Errorf("%s: got %s, want %s", typed, got, want)
		}
	}
}

func TestAddOfABareNameNamesThePackages(t *testing.T) { //nolint:paralleltest // t.Chdir
	replyHub(t, `{"packages":[{"owner":"github.com/rattlery","name":"semver"},`+
		`{"owner":"github.com/acme","name":"semver"},`+
		`{"owner":"github.com/acme","name":"semver-range"}],"total":3}`)

	code, _, errText := runCLI(t, cmdAdd, bare)
	if code != exitUsage || strings.Contains(errText, "bad package spec") ||
		strings.Contains(errText, "semver-range") {
		t.Fatal(code, errText)
	}

	has(t, errText, "nothing was added", "github.com/rattlery/semver", "github.com/acme/semver")

	if state := projectState(t); strings.Contains(state, "true") {
		t.Fatal(state)
	}
}

func TestEveryCommandNamesThePackagesForABareName(t *testing.T) { //nolint:paralleltest // t.Chdir
	replyHub(t, `{"packages":[{"owner":"github.com/rattlery","name":"semver"}],"total":1}`)
	writeFile(t, "rtly.lock", lockedLib)

	for _, args := range [][]string{
		{cmdInfo, bare},
		{cmdDocs, bare},
		{cmdRemove, bare},
		{cmdUpdate, bare},
		{cmdWhy, bare},
		{cmdOverride, bare, "."},
		{cmdRecheck, bare},
		{cmdYank, bare + "@1.0.0"},
	} {
		code, _, errText := runCLI(t, args...)
		if code != exitUsage {
			t.Error(args, code, errText)
		}

		has(t, errText, "rtly "+args[0]+" did nothing", "github.com/rattlery/semver")
	}
}

func TestSearchOfflineSaysItNeedsTheNetwork(t *testing.T) { //nolint:paralleltest // t.Chdir
	replyHub(t, `{"packages":[],"total":0}`)

	for _, args := range [][]string{
		{cmdSearch, "uuid", flagOffline},
		{cmdSearch, flagOffline, "--functions", "uuid"},
	} {
		code, _, errText := runCLI(t, args...)
		if code != exitNetwork || !strings.Contains(errText, "search needs the network") ||
			strings.Contains(errText, "http") {
			t.Error(args, code, errText)
		}
	}
}

func TestSearchDoesNotCallNoContractsProved(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := oneHub(t)
	served.Package = `{"versions":[{"version":"1.0.0","tier":"proved","via":"import",` +
		`"recheck":{"status":"rechecked"}}]}`
	served.Verdict = wordSigned
	under := served.Server.Config.Handler
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, r *http.Request) {
			if r.URL.Path != searchPath {
				under.ServeHTTP(resp, r)

				return
			}

			_, err := io.WriteString(resp, `{"packages":[{"owner":"github.com/acme","name":"lib",`+
				`"latest":"1.0.0","tier":"proved","contracts":"0 of 959 functions"}],"total":1}`)
			if err != nil {
				t.Error(err)
			}
		},
	)

	out := mustRun(t, cmdSearch, "lib")
	has(t, out, "    Proof: none of 959 functions has a proved contract. ")

	if strings.Contains(out, "Proved") || strings.Count(strings.ToLower(out), "re-checked") != 1 {
		t.Fatal(out)
	}
}

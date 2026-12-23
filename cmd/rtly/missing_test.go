package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func replyOf(t *testing.T, out string) map[string]any {
	t.Helper()

	var reply map[string]any

	err := json.Unmarshal([]byte(out), &reply)
	if err != nil {
		t.Fatal(err, out)
	}

	return reply
}

func twoPackages(t *testing.T) {
	t.Helper()

	served := oneHub(t)
	served.AddPackage(t, "acme", "leaf", map[string][]byte{ver100: fetchtest.Tar(t)})
}

func TestEveryAddedPackageHasARow(t *testing.T) { //nolint:paralleltest // t.Chdir and a hub
	twoPackages(t)

	rows, listed := replyOf(t, mustRun(t, cmdAdd, libName, leafName, "--json"))["added"].([]any)
	if !listed || len(rows) != 2 {
		t.Fatal(rows)
	}

	err := os.RemoveAll(".rtly")
	if err != nil {
		t.Fatal(err)
	}

	rows, listed = replyOf(t, mustRun(t, cmdFetch, "--json"))["added"].([]any)
	if !listed || len(rows) != 2 {
		t.Fatal(rows)
	}
}

func TestAddSaysWhenTheHubCouldNotRecheck(t *testing.T) { //nolint:paralleltest // t.Chdir and a hub
	served := oneHub(t)
	served.Package = `{"versions":[{"version":"1.0.0",` +
		`"recheck":{"status":"skipped","reason":"the build failed in three tries"}}]}`

	out := mustRun(t, cmdAdd, libName)
	if !strings.Contains(out, "Cannot be re-checked (the build failed in three tries)") {
		t.Fatal(out)
	}
}

func TestEveryCommandAnswersAMissingLockAlike(t *testing.T) {
	t.Chdir(t.TempDir())

	var first string

	done := []string{cmdUpdate, cmdVendor, cmdTree, cmdList, cmdLicenses}

	for _, args := range [][]string{
		{cmdVerify},
		{cmdFetch},
		{cmdLock},
		{cmdOutdated},
		{cmdAudit},
		{cmdUpdate},
		{cmdUpdate, libName},
		{cmdVendor},
		{cmdRemove, libName},
		{cmdWhy, libName},
		{cmdTree},
		{cmdList},
		{cmdLicenses},
		{cmdSBOM},
	} {
		code, out, errText := runCLI(t, args...)
		if first == "" {
			first = errText
		}

		want := exitUsage
		if len(args) == 1 && slices.Contains(done, args[0]) {
			want = exitOK
		}

		if code != want || out != "" || errText != first ||
			!strings.Contains(errText, "no rtly.lock in ") {
			t.Errorf("%v: %d %q %q", args, code, out, errText)
		}
	}
}

func TestAMissingPackageHasTheCodeNotFound(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	for _, args := range [][]string{
		{cmdAdd, "github.com/acme/absent"}, {cmdAdd, "github.com/acme/absent@1.0.0"}, {cmdInfo, "github.com/acme/absent"},
	} {
		code, out, errText := runCLI(t, append(args, "--json")...)
		failure, ok := replyOf(t, out)["error"].(map[string]any)

		if !ok || code != exitRefused || failure["code"] != "not_found" {
			t.Errorf("%v: %d %q %q", args, code, out, errText)
		}
	}
}

func TestAWrongLineInRtlyTomlIsSaidOnce(t *testing.T) { //nolint:paralleltest // t.Chdir and a hub
	twoPackages(t)
	mustRun(t, cmdAdd, libName, leafName)

	for text, want := range map[string]string{
		"[dependencies]\n": `such as dependencies = ["github.com/acme/widgets"]`,
		"depends = [1]\n":  `unknown key "depends"`,
	} {
		writeFile(t, "rtly.toml", text)

		for _, command := range []string{cmdVerify, cmdFetch} {
			code, out, errText := runCLI(t, command)
			said := out + errText

			if code != exitUsage || strings.Count(said, want) != 1 ||
				strings.Contains(said, "verification failed") {
				t.Errorf("%s: %d %q", command, code, said)
			}
		}
	}
}

func TestSearchSuggestsANearName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch {
		case req.URL.Path != "/v0/search":
			http.NotFound(resp, req)
		case req.URL.Query().Get("q") == "":
			writeBody(t, resp, `{"packages":[{"owner":"rattlery","name":"semver"}],"total":1}`)
		default:
			writeBody(t, resp, `{"packages":[],"total":0}`)
		}
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	out := mustRun(t, cmdSearch, "semvr")
	if !strings.Contains(out, "Did you mean github.com/rattlery/semver?") {
		t.Fatal(out)
	}

	_, _, errText := runCLI(t, cmdAdd, "ratlery/semver")
	if !strings.Contains(errText, "Close names: github.com/rattlery/semver") {
		t.Fatal(errText)
	}
}

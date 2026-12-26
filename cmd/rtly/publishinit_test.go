package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
)

func TestATakenImportSaysRattleryImportedIt(t *testing.T) { //nolint:paralleltest // t.Chdir
	for via, want := range map[string]string{
		`,"via":"import","publisher":"import:github:1"`: "Rattlery imported 0.1.0 from your repository",
		"": "is already published with other files",
	} {
		live, _, deps := bumpProject(t, takenVersion, "")

		target, err := url.Parse(live.Server.URL)
		if err != nil {
			t.Fatal(err)
		}

		behind := httputil.NewSingleHostReverseProxy(target)
		front := httptest.NewServer(
			http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
				if strings.HasPrefix(req.URL.Path, "/v0/packages/") {
					page := `{"versions":[{"version":"0.1.0"` + via + `}]}`

					_, _ = io.WriteString(resp, page) //nolint:errcheck // a test

					return
				}

				behind.ServeHTTP(resp, req)
			}),
		)
		t.Cleanup(front.Close)
		deps.client.Base = front.URL

		err = prepareHere(deps)
		if err == nil || !strings.Contains(err.Error(), want) ||
			!strings.Contains(err.Error(), "rtly bump patch") {
			t.Errorf("%q: %v", via, err)
		}
	}
}

func TestInitDoesNotOfferAVersionTheHubHolds(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, out, deps := bumpProject(t, takenVersion, "")
	git(t, "init", "-q")
	git(t, "add", "-A")
	git(t, "tag", "--no-sign", "v0.1.0", git(t, "commit-tree", "-m", "x", git(t, "write-tree")))

	sayNext(t.Context(), deps, project{
		dir: ".", name: libName, version: takenVersion, written: true, stated: false,
	})

	if said := out.String(); !strings.Contains(said, "run rtly bump patch") ||
		strings.Contains(said, "Or publish") {
		t.Error(said)
	}
}

func TestAWrittenWorkflowIsNotAskedForAgain(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, _, deps := bumpProject(t, "0.1.1", "")
	put(t, ".github/workflows/rattlery.yml", "- run: rtly publish --yes\n")

	code := prepareHere(deps)
	if code == nil || !strings.Contains(code.Error(), "Fix: commit, then push the tag v0.1.1") ||
		strings.Contains(code.Error(), "init --ci") {
		t.Fatal(code)
	}

	said := howToProve(deps, ".")
	if strings.Contains(said, "init --ci") {
		t.Error(said)
	}
}

func TestPublishAllNamesThePackageWithoutAModule(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, "crates/one/rattlery.json", "{}")

	code, out, errText := runCLI(t, cmdPublish, "--all", flagDryRun)
	if code != exitUsage ||
		!strings.Contains(out+errText, "rtly publish crates/one, or publish the root") {
		t.Error(code, out, errText)
	}
}

func TestBumpNamesTheFileItLeaves(t *testing.T) { //nolint:paralleltest // t.Chdir
	bumpFolder(t)
	put(t, "rattle.toml", "[package]\nversion = \"1.0.0\"\n")

	code, out, errText := runCLI(t, cmdBump, bumpPatch)
	if code != exitOK ||
		!strings.Contains(out, "does not change rattle.toml, which still says 1.0.0") {
		t.Error(code, out, errText)
	}
}

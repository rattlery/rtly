package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/initman"
)

const fangRule = "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n\n" +
	"rattle_library(\n    name = \"fang\",\n"

func fangProject(t *testing.T, attr string) {
	t.Helper()
	dryProject(t)
	put(t, "MODULE.bazel", "module(name = \"fang\")\n")
	put(t, "BUILD.bazel", fangRule+"    "+attr+",\n)\n")
	put(t, "src/lib.rs", "fn f() {}\n")
	put(t, "rattlery.json", manifestText(t, anyName, anyVersion))
}

func TestUnsupportedSettingPublishesWithOneWarning(t *testing.T) { //nolint:paralleltest // t.Chdir
	fangProject(t, "proves_on_build = False")

	code, out, errOut := runCLI(t, cmdPublish, flagDryRun)
	if code != exitOK || !strings.Contains(out, "Claims: none") ||
		strings.Count(out+errOut, "proves_on_build") != 1 ||
		!strings.Contains(out+errOut, "show no proofs") {
		t.Fatalf("code %d, out %q, err %q", code, out, errOut)
	}
}

func TestEveryOutsideDependencyIsNamed(t *testing.T) { //nolint:paralleltest // t.Chdir
	fangProject(t, "deps = [\"@coil\", \"@venom//lib:venom\"]")

	_, out, errOut := runCLI(t, cmdPublish, flagDryRun)
	for _, want := range []string{"rtly search coil", "rtly search venom"} {
		if !strings.Contains(out+errOut, want) {
			t.Fatalf("missing %q: out %q, err %q", want, out, errOut)
		}
	}
}

func TestClaimSaysHowToTakeAPackageOver(t *testing.T) {
	t.Parallel()

	code, _, errOut := runCLI(t, "claim")
	if code != exitUsage || !strings.Contains(errOut, "publishing its next version") ||
		!strings.Contains(errOut, claimPage) {
		t.Fatalf("code %d, err %q", code, errOut)
	}
}

func TestSubfolderTakesTheNameTheHubHas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v0/packages/github.com/acme/mono" {
			resp.WriteHeader(http.StatusNotFound)

			return
		}

		_, _ = resp.Write([]byte("{}")) //nolint:errcheck // a test reply
	}))
	defer srv.Close()

	t.Chdir(t.TempDir())
	git(t, "init", "-q")
	git(t, "remote", "add", "origin", "https://github.com/acme/mono.git")
	put(t, "experimental/rattle/lib.rs", "fn f() {}\n")

	var out bytes.Buffer

	deps := testEnv(&out)
	deps.client = &hub.Client{Base: srv.URL, HTTP: srv.Client()}

	opts := new(initman.Options)
	usePublishedName(t.Context(), deps, "experimental/rattle", opts)

	if opts.Name != "github.com/acme/mono" || len(opts.Notes) != 1 {
		t.Fatalf("name %q, notes %q", opts.Name, opts.Notes)
	}

	put(t, "MODULE.bazel", "module(name = \"mono\")\n")

	opts = new(initman.Options)
	usePublishedName(t.Context(), deps, "experimental/rattle", opts)

	if opts.Name != "" || !slices.ContainsFunc(opts.Notes, func(note string) bool {
		return strings.Contains(note, "rtly init --name github.com/acme/mono")
	}) {
		t.Fatalf("name %q, notes %q", opts.Name, opts.Notes)
	}
}

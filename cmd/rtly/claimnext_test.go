package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/say"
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

// monoHub has github.com/acme/mono and answers every other package with status.
func monoHub(t *testing.T, status int) env {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v0/packages/github.com/acme/mono" {
			resp.WriteHeader(status)

			return
		}

		_, _ = resp.Write([]byte("{}")) //nolint:errcheck // a test reply
	}))
	t.Cleanup(srv.Close)

	t.Chdir(t.TempDir())
	git(t, "init", "-q")
	git(t, "remote", "add", "origin", "https://github.com/acme/mono.git")

	deps := testEnv(new(bytes.Buffer))
	deps.client = &hub.Client{Base: srv.URL, HTTP: srv.Client()}

	return deps
}

func namedIn(t *testing.T, deps env, folder, library string) *initman.Options {
	t.Helper()
	put(t, folder+"/BUILD.bazel", "rattle_library(\n    name = \""+library+"\",\n)\n")
	put(t, folder+"/src/lib.rs", "fn f() {}\n")

	opts := new(initman.Options)
	usePublishedName(t.Context(), deps, folder, opts)

	return opts
}

func suggestsMono(opts *initman.Options) bool {
	return opts.Name == "" && slices.ContainsFunc(opts.Notes, func(note string) bool {
		return strings.Contains(note, "rtly init --name github.com/acme/mono")
	})
}

func TestSubfolderTakesTheNameTheHubHas(t *testing.T) { //nolint:paralleltest // t.Chdir
	deps := monoHub(t, http.StatusNotFound)

	opts := namedIn(t, deps, "experimental/rattle", "mono")
	if opts.Name != "github.com/acme/mono" || len(opts.Notes) != 1 {
		t.Fatalf("name %q, notes %q", opts.Name, opts.Notes)
	}

	other := namedIn(t, deps, "tools/b", "b")
	if !suggestsMono(other) {
		t.Fatalf("an unrelated folder: name %q, notes %q", other.Name, other.Notes)
	}

	put(t, "MODULE.bazel", "module(name = \"mono\")\n")

	rooted := namedIn(t, deps, "experimental/rattle", "mono")
	if !suggestsMono(rooted) {
		t.Fatalf("under a root package: name %q, notes %q", rooted.Name, rooted.Notes)
	}
}

func TestAFailingHubNamesNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, status := range []int{ //nolint:paralleltest // t.Chdir
		http.StatusInternalServerError, http.StatusForbidden,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			opts := namedIn(t, monoHub(t, status), "experimental/rattle", "mono")
			if opts.Name != "" {
				t.Fatalf("name %q, notes %q", opts.Name, opts.Notes)
			}
		})
	}
}

func TestOnlyRefusedLibrariesAreLeftOut(t *testing.T) { //nolint:paralleltest // t.Chdir
	fangProject(t, "deps = [\"@coil\"]")
	put(t, "hex/BUILD.bazel", strings.ReplaceAll(fangRule, "fang", "hex")+")\n")
	put(t, "hex/src/lib.rs", "fn f() {}\n")

	limit := limitOf(".", claims.Check(".").Warnings)
	if !slices.Equal(limit.libraries(), []string{"fang"}) {
		t.Fatalf("refused %v", limit.libraries())
	}

	const row = `{"name":%q,"status":"proved","covers":"%s::%s"}`

	earlier := `{"properties":[` + fmt.Sprintf(row, "take", "fang", "take") + "," +
		fmt.Sprintf(row, "give", "hex", "give") + "]}"
	live := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Now(), Claims: earlier, Data: fetchtest.Tar(t)},
	})

	deps := testEnv(new(bytes.Buffer))
	deps.client = &hub.Client{Base: live.Server.URL, HTTP: live.Server.Client()}

	said := strings.Join(weakerThanEarlier(t.Context(), deps, libName, nextPatch)(
		[]byte(`{"properties":[]}`), limit.libraries()), " ")
	if !strings.Contains(said, "(give)") {
		t.Fatalf("%q", said)
	}
}

func TestCIShowsWhyNoProofsWentOut(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case tokenPath:
			reply(t, resp, `{"value":"jwt"}`)
		case oidcPath:
			reply(t, resp, `{"pass":"p1","login":"bot"}`)
		default:
			reply(t, resp, `{"name":"a/b","version":"1.0.0"}`)
		}
	}))
	t.Cleanup(srv.Close)

	summary := filepath.Join(t.TempDir(), "summary")

	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", srv.URL+"/token")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")
	t.Setenv("GITHUB_STEP_SUMMARY", summary)

	var out bytes.Buffer

	deps := testEnv(say.Safe(&out))
	deps.client = &hub.Client{Base: srv.URL, HTTP: srv.Client()}

	const why = "no proofs, since 100% of it"

	err := upload(t.Context(), deps, &release{
		limit:  &hubLimit{said: []string{why}, refused: nil},
		runner: nil, name: pkgAB, version: ver100, signature: "", folder: "", confirmed: "",
		archive: nil, claims: nil, hubWarnings: nil, signLocally: false, inCI: true, checked: true,
	})
	written, readErr := os.ReadFile(summary) //nolint:gosec // a temp file

	if err != nil || readErr != nil || !strings.Contains(string(written), why) ||
		!strings.Contains(out.String(), "::warning::no proofs, since 100%25 of it\n") {
		t.Fatalf("%v %v: log %q, summary %q", err, readErr, out.String(), written)
	}
}

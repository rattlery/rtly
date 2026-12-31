package main

import (
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

const lockText = "[[package]]\nname = \"github.com/foo/bar\"\nversion = \"1.0.0\"\nsha256 = \"sha256:" +
	"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\"\nindex = 1\n"

func tell(t *testing.T, writer io.Writer, text string) {
	t.Helper()

	_, err := io.WriteString(writer, text)
	if err != nil {
		t.Error(err)
	}
}

func ciHub(t *testing.T, handler http.HandlerFunc) {
	t.Helper()

	srv := httptest.NewServer(handler)
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, err := w.Write([]byte(`{"value":"jwt"}`))
		if err != nil {
			t.Error(err)
		}
	}))

	t.Cleanup(srv.Close)
	t.Cleanup(tokens.Close)
	t.Setenv("RTLY_HUB", srv.URL)
	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_URL", tokens.URL)
	t.Setenv("ACTIONS_ID_TOKEN_REQUEST_TOKEN", "req")
	t.Chdir(t.TempDir())
}

func TestNotFoundNamesWhatWasLookedFor(t *testing.T) { //nolint:paralleltest // env
	ciHub(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })

	_, _, errText := runCLI(t, cmdAdd, "github.com/foo/bar@1.0.0")
	if !strings.Contains(
		errText,
		"github.com/foo/bar@1.0.0 not found: the package github.com/foo/bar does not exist",
	) {
		t.Errorf("err %q", errText)
	}

	_, _, errText = runCLI(t, cmdAdd, "github.com/foo/bar")
	if !strings.Contains(errText, "github.com/foo/bar does not exist on the hub (404)") {
		t.Errorf("err %q", errText)
	}
}

func TestMissingVersionIsNamedApart(t *testing.T) { //nolint:paralleltest // env
	ciHub(t, func(w http.ResponseWriter, _ *http.Request) {
		tell(t, w, fmt.Sprintf(
			`{"name":"github.com/foo/bar","vers":"2.0.0","sha256":"%s","tier":"t","size":1,"index":1}`+"\n",
			strings.Repeat("a", 64),
		))
	})

	code, _, errText := runCLI(t, cmdAdd, "github.com/foo/bar@1.0.0")
	if code != exitRefused ||
		!strings.Contains(errText, "github.com/foo/bar@1.0.0 not found: the package exists") ||
		!strings.Contains(errText, "published: 2.0.0") {
		t.Errorf("code %d, err %q", code, errText)
	}
}

func TestFetchNamesTheLockEntry(t *testing.T) { //nolint:paralleltest // env
	ciHub(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	writeFile(t, "rtly.lock", lockText)

	_, _, errText := runCLI(t, cmdFetch)
	if !strings.Contains(errText, "rtly.lock entry github.com/foo/bar@1.0.0: ") {
		t.Errorf("err %q", errText)
	}
}

func TestReplyBodyIsNeverEchoed(t *testing.T) { //nolint:paralleltest // env
	ciHub(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		tell(t, w, "SECRET-BODY")
	})

	for _, args := range [][]string{{cmdLogin}, {cmdYank, "github.com/foo/bar@1.0.0"}, {cmdAdd, fooBar}} {
		_, _, errText := runCLI(t, args...)
		if strings.Contains(errText, "SECRET-BODY") {
			t.Errorf("%v echoed the body: %q", args, errText)
		}
	}

	_, _, errText := runCLI(t, cmdLogin)
	if !strings.Contains(errText, "the hub refused (400): Bad Request") {
		t.Errorf("err %q", errText)
	}
}

func TestReplyJSONMessageIsUsed(t *testing.T) { //nolint:paralleltest // env
	ciHub(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		tell(t, w, `{"error":"BAD","message":"the token is stale"}`)
	})

	_, _, errText := runCLI(t, cmdLogin)
	if !strings.Contains(errText, "the token is stale") {
		t.Errorf("err %q", errText)
	}
}

func TestLoginYankAndSearchNotFoundWording(t *testing.T) {
	ciHub(t, func(writer http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, "/v0/login") {
			tell(t, writer, `{"pass":"p","login":"foo"}`)

			return
		}

		writer.WriteHeader(http.StatusNotFound)
	})

	_, _, errText := runCLI(t, cmdYank, "github.com/foo/bar@1.0.0")
	if !strings.Contains(errText, "github.com/foo/bar@1.0.0 does not exist on the hub (404)") {
		t.Errorf("yank err %q", errText)
	}

	t.Setenv("GITHUB_ACTIONS", "")

	code, _, errText := runCLI(t, cmdSearch, "x")
	if code != exitRefused || !strings.Contains(errText, "was not found on the hub (404)") {
		t.Errorf("search: code %d, err %q", code, errText)
	}
}

func TestLoginNotFoundWording(t *testing.T) { //nolint:paralleltest // env
	ciHub(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })

	_, _, errText := runCLI(t, cmdLogin)
	if !strings.Contains(errText, "/v0/login/oidc was not found on the hub (404)") {
		t.Errorf("login err %q", errText)
	}
}

func TestEmptyHubEnvIsAnError(t *testing.T) {
	t.Setenv("RTLY_HUB", "")
	t.Chdir(t.TempDir())

	for _, args := range [][]string{{cmdAdd, fooBar}, {cmdDoctor}} {
		code, _, errText := runCLI(t, args...)
		want := "RTLY_HUB is set but empty: unset it to use https://api.rattlery.dev"

		if code != exitUsage || !strings.Contains(errText, want) {
			t.Errorf("%v: code %d, err %q", args, code, errText)
		}
	}
}

func TestEmptyVersionIsRefusedBeforeAnyRequest(t *testing.T) { //nolint:paralleltest // env
	var hits atomic.Int32

	ciHub(t, func(http.ResponseWriter, *http.Request) { hits.Add(1) })

	code, _, errText := runCLI(t, cmdAdd, "github.com/foo/bar@")
	if code != exitUsage || !strings.Contains(errText, "has an @ but no version") ||
		hits.Load() != 0 {
		t.Errorf("code %d, hits %d, err %q", code, hits.Load(), errText)
	}
}

func TestUnreadableLockHasPlainCause(t *testing.T) {
	t.Chdir(t.TempDir())

	err := os.Mkdir("rtly.lock", 0o700)
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{cmdFetch, cmdVerify} {
		code, _, errText := runCLI(t, name)
		if code != exitRefused ||
			!strings.Contains(errText, "cannot read rtly.lock: it is a folder, not a file") ||
			strings.Contains(errText, "add again") {
			t.Errorf("%s: code %d, err %q", name, code, errText)
		}
	}
}

func TestVerifyNotInstalledHasNoStrayColon(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "rtly.lock", lockText)

	_, _, errText := runCLI(t, cmdVerify)
	if strings.Contains(errText, "1.0.0: is not") ||
		strings.Contains(errText, "1.0.0: not installed") {
		t.Errorf("err %q", errText)
	}
}

func TestPublishHelpListsTheManifestFields(t *testing.T) {
	t.Parallel()

	_, out, _ := runCLI(t, cmdHelp, cmdPublish)
	if !strings.Contains(out, "rattlery.json holds these fields:") {
		t.Fatalf("help %q", out)
	}

	for _, field := range pack.Fields() {
		if !strings.Contains(out, "  "+field.Name+" ") {
			t.Errorf("publish help misses %s", field.Name)
		}
	}
}

func TestClaimsHelpNamesTheToolchainFetch(t *testing.T) {
	t.Parallel()

	_, out, _ := runCLI(t, cmdHelp, cmdClaims)
	if !strings.Contains(out, "Network: not needed with a toolchain installed.") ||
		!strings.Contains(out, "\n  3  ") {
		t.Errorf("claims help %q", out)
	}
}

func TestCommandHelpSaysNetworkAndFiles(t *testing.T) {
	t.Parallel()

	_, out, _ := runCLI(t, cmdHelp, cmdInit)
	if !strings.Contains(out, "Network: not needed with a toolchain installed.") ||
		!strings.Contains(out, "Files: writes rattlery.json") ||
		strings.Contains(out, "\n  4  ") {
		t.Errorf("init help %q", out)
	}

	_, out, _ = runCLI(t, cmdHelp, cmdFetch)
	if !strings.Contains(out, "Network: needed.") ||
		!strings.Contains(out, "unless RTLY_HUB is set") ||
		!strings.Contains(out, "Files: writes .rtly/pkgs") ||
		strings.Contains(out, "\n  6  ") {
		t.Errorf("fetch help %q", out)
	}

	_, out, _ = runCLI(t, cmdHelp, cmdVerify)
	if !strings.Contains(out, "\n  6  a package in rtly.lock is not installed") {
		t.Errorf("verify help %q", out)
	}
}

func readDoc(t *testing.T, path string) string {
	t.Helper()

	data, err := fs.ReadFile(os.DirFS("../.."), path)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestReadmeCarriesInstallLinesAndFields(t *testing.T) {
	t.Parallel()

	readme := readDoc(t, "README.md")
	usage := readDoc(t, "docs/usage.md")
	publishing := readDoc(t, "docs/publishing.md")

	winget, script := strings.Index(readme, "winget install Rattlery.rtly"),
		strings.Index(readme, "irm https://rattlery.dev/install.ps1 | iex")
	if winget < 0 || winget > script {
		t.Error("README does not put winget first for Windows")
	}

	installs := []string{
		"curl -fsSL https://rattlery.dev/install.sh | sh",
		"irm https://rattlery.dev/install.ps1 | iex",
	}

	for _, want := range installs {
		if !strings.Contains(readme, want) {
			t.Errorf("README misses %q", want)
		}
	}

	for _, want := range []string{"rtly --version", "rtly help"} {
		if !strings.Contains(usage, want) {
			t.Errorf("usage misses %q", want)
		}
	}

	for _, field := range pack.Fields() {
		want := "| `" + field.Name + "` | " + field.Holds + " |"
		if !strings.Contains(publishing, want) {
			t.Errorf("publishing misses %q", want)
		}
	}

	if strings.Contains(readme, "rattlery.com/install") {
		t.Error("README points at rattlery.com for the install")
	}
}

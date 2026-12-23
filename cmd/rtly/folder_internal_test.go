package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/zalando/go-keyring"
)

func TestLaptopPublishSendsTheFolderOfItsOwnRepository(t *testing.T) {
	keyring.MockInit()

	var sent string

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/publish") {
			sent = req.FormValue("folder")
		}

		reply(t, resp, `{"name":"github.com/acme/hex","version":"1.0.0"}`)
	}))
	t.Cleanup(srv.Close)

	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")
	t.Setenv("RTLY_HUB", srv.URL)
	t.Setenv(ownerkey.EnvKey, filepath.Join(t.TempDir(), "none"))

	err := keep.Default(srv.URL).Save(keep.Entry{Pass: "p1", Login: "ada"})
	if err != nil {
		t.Fatal(err)
	}

	top := t.TempDir()
	t.Chdir(top)

	inRepo(t, "init", "-q")
	inRepo(t, "remote", "add", "origin", "https://github.com/acme/hex.git")

	dir := filepath.Join("libs", "hex")
	put(t, filepath.Join(dir, "README.md"), "A library.\n")

	bin := t.TempDir()
	fakePrograms(t, bin)

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	mustRun(
		t, cmdInit, "--name", "github.com/acme/hex", "--version", ver100, "--license", "MIT", dir,
	)

	var out bytes.Buffer

	deps := testEnv(&out)
	deps.stdin, deps.canPublish = strings.NewReader(""), true
	deps.client = &hub.Client{Base: srv.URL, HTTP: srv.Client()}

	err = publishCmd(t.Context(), deps, []string{flagYes, dir})
	if err != nil || sent != "libs/hex" {
		t.Fatal(err, sent, out.String())
	}

	inRepo(t, "remote", "set-url", "origin", "git@github.com:ada/dotfiles.git")

	out.Reset()

	err = publishCmd(t.Context(), deps, []string{flagYes, dir})
	if err != nil || sent != "" || strings.Contains(out.String(), "libs/hex") {
		t.Fatal(err, sent, out.String())
	}
}

func inRepo(t *testing.T, args ...string) {
	t.Helper()

	_, err := pack.Git(t.Context(), ".", args...)
	if err != nil {
		t.Fatal(err)
	}
}

func fakePrograms(t *testing.T, bin string) {
	t.Helper()

	for _, name := range []string{anttTool, anttTool + ".exe"} {
		put(t, filepath.Join(bin, name), "x")

		err := os.Chmod(filepath.Join(bin, name), 0o700) //nolint:gosec // a program
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestInitAboveSeveralPackagesSaysSo(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, filepath.Join("hex", "rattlery.json"), "{}")
	put(t, filepath.Join("libs", "text", "rattlery.json"), "{}")

	code, out, errText := runCLI(
		t, cmdInit, "--name", "github.com/acme/all", "--version", ver100, "--license", "MIT",
		"--description", "All of them.", "--toolchain", "sha256:"+strings.Repeat("a", 64),
	)
	if code != exitOK || !strings.Contains(out, "packages in hex, libs/text below .") ||
		!strings.Contains(out, "run rtly init hex") {
		t.Fatal(code, out, errText)
	}

	_, err := os.Stat("rattlery.json")
	if err != nil {
		t.Fatal(err)
	}
}

func TestRepoFolder(t *testing.T) {
	t.Parallel()

	top := t.TempDir()
	nested := filepath.Join(top, "libs", "hex")

	err := os.MkdirAll(nested, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	_, err = pack.Git(t.Context(), top, "init", "-q")
	if err != nil {
		t.Fatal(err)
	}

	for dir, want := range map[string]string{top: "", nested: "libs/hex"} {
		if got := repoFolder(t.Context(), dir); got != want {
			t.Errorf("%s: got %q, want %q", dir, got, want)
		}
	}
}

package main

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/zalando/go-keyring"
)

func onlyAnttOnPath(t *testing.T) {
	t.Helper()

	bin := t.TempDir()

	for _, name := range []string{anttTool, anttTool + ".exe"} {
		put(t, filepath.Join(bin, name), anttTool)

		err := os.Chmod(filepath.Join(bin, name), 0o700) //nolint:gosec // a program
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("PATH", bin)
}

const packedVersion = "0.2.0"

func fakeRattle(t *testing.T) {
	t.Helper()

	rattle := t.TempDir()
	put(t, filepath.Join(rattle, "rattle", "MODULE.bazel"), "module(name = \"rattle\")\n")
	put(t, filepath.Join(rattle, "rattle", "build", "rattle"), "rattle")
	t.Setenv("RATTLE_HOME", rattle)
}

func TestPublishWarnsAboutAHomePathThatIsUploaded(t *testing.T) {
	keyring.MockInit()

	archive := fetchtest.TarWith(t, "module a\n")
	live := fetchtest.New(t, "acme", "lib", map[string][]byte{"0.0.1": archive})
	runHub(t, live)
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	err := keep.Default(live.Server.URL).Save(keep.Entry{Pass: "p1", Login: "acme"})
	if err != nil {
		t.Fatal(err)
	}

	fakeRattle(t)

	onlyAnttOnPath(t)

	const override = "local_path_override(module_name = \"rattle\", path = \"/home/ada/rattle\")"

	put(t, "README.md", "a library\n")
	mustRun(t, cmdInit, flagName, "github.com/acme/widgets", flagDescription, aLibrary,
		flagLicense, newLicense, flagToolchain, newestHash)
	put(t, "MODULE.bazel", "module(name = \"w\")\n# path = \"/home/x\"\n"+override+"\n")

	var out, errs bytes.Buffer

	deps := env{
		stdin: strings.NewReader(""), stdout: &out, errlog: log.New(&errs, "", 0), progress: nil,
		client: &hub.Client{Base: live.Server.URL, HTTP: live.Server.Client()}, canPublish: true,
	}

	const want = "MODULE.bazel line 3 names a folder in your home directory"

	err = publishCmd(context.Background(), deps, []string{flagDryRun})
	if err != nil || !strings.Contains(out.String(), want) {
		t.Fatalf("dry run: %v: %s", err, out.String())
	}

	out.Reset()

	err = publishCmd(context.Background(), deps, []string{flagYes})
	if len(live.Uploads) != 1 || !strings.Contains(out.String(), want) {
		t.Fatalf("publish: %v: %s %s", err, out.String(), errs.String())
	}

	dest := filepath.Join(t.TempDir(), "files")

	err = fetch.Extract(live.Uploads[0].Archive, dest)
	if err != nil {
		t.Fatal(err)
	}

	sent, err := os.ReadFile(filepath.Join(dest, "MODULE.bazel")) //nolint:gosec // a temp folder
	if err != nil || !strings.Contains(string(sent), override) {
		t.Errorf("uploaded MODULE.bazel: %v %q", err, sent)
	}

	warnsWhenPacked(t, deps, &out, want)
}

func warnsWhenPacked(t *testing.T, deps env, out *bytes.Buffer, want string) {
	t.Helper()

	bundle := filepath.Join(t.TempDir(), "bundle")
	archivePath := filepath.Join(bundle, "archive.tar.gz")

	for _, step := range []func() error{
		func() error {
			return packCmd(context.Background(), deps, []string{
				"--out", bundle, flagName, acmeWidgets, "--version", packedVersion,
				flagDescription, aLibrary, flagLicense, newLicense, flagToolchain, newestHash,
			})
		},
		func() error {
			return publishCmd(context.Background(), deps, []string{flagArchive, archivePath, flagDryRun})
		},
		func() error {
			return publishCmd(context.Background(), deps, []string{flagArchive, archivePath, flagYes})
		},
	} {
		out.Reset()

		err := step()
		if err != nil || !strings.Contains(out.String(), want) {
			t.Fatalf("archive: %v: %s", err, out.String())
		}
	}
}

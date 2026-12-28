package main

import (
	"bytes"
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
)

const appModule = "module(name = \"app\")\n"

func testEnv(out io.Writer) env {
	return env{
		stdin: nil, stdout: out, errlog: log.New(out, "", 0), client: nil,
		canPublish: false, progress: nil,
	}
}

func put(t *testing.T, path, text string) {
	t.Helper()

	err := os.MkdirAll(filepath.Dir(path), 0o750)
	if err == nil {
		err = os.WriteFile(path, []byte(text), 0o600) //nolint:gosec // paths of the test itself
	}

	if err != nil {
		t.Fatal(err)
	}
}

func TestUpdateMovesTheBazelDep(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, out, pkg := updateFixture(t, 200*time.Hour, provedClaims)
	put(t, "MODULE.bazel",
		appModule+"bazel_dep(name = \"rtly_github.com_acme_lib\", version = \"1.0.0\") # pinned\n")

	_, err := updateOne(context.Background(), testEnv(out), client, &pkg, applyUpdate)
	if err != nil {
		t.Fatal(err)
	}

	file, err := lock.Read(".")
	if err != nil {
		t.Fatal(err)
	}

	err = bazel.Check(".", file)
	got := readText(t, "MODULE.bazel")

	if err != nil || !strings.Contains(got, "version = \"1.1.0\") # pinned") {
		t.Fatalf("%v %q", err, got)
	}
}

func addBazel(
	t *testing.T,
	extra map[string]string,
) ([]fetch.Result, *bytes.Buffer) {
	t.Helper()
	t.Chdir(t.TempDir())
	put(t, "MODULE.bazel", appModule)

	served := fetchtest.New(t, "acme", "lib", map[string][]byte{
		ver100: fetchtest.TarFiles(t, "module a\n", "name = \"x\"\n", extra),
	})
	client := served.Client()

	all, err := client.AddTree(context.Background(), ".", libName, true)
	if err != nil {
		t.Fatal(err)
	}

	out := new(bytes.Buffer)

	err = recordAdd(t.Context(), out, &all[0])
	if err != nil {
		t.Fatal(err)
	}

	return all, out
}

func TestRemoveLastKeepsTheUsersRegistry(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, out := addBazel(t, nil)

	deps := testEnv(out)
	deps.client = hub.New()

	err := removeCmd(context.Background(), deps, []string{libName})
	if err != nil {
		t.Fatal(err)
	}

	file, err := lock.Read(".")
	if err != nil || len(file.Packages) != 0 {
		t.Fatalf("%+v %v", file, err)
	}

	_, statErr := os.Stat(filepath.Join(".rtly", "pkgs", "github.com", "acme", "lib"))
	rc := readText(t, ".bazelrc")

	if !os.IsNotExist(statErr) || rc != "common --registry=https://bcr.bazel.build\n" ||
		strings.Contains(readText(t, "MODULE.bazel"), "rtly_") ||
		!strings.Contains(out.String(), "Removed github.com/acme/lib") {
		t.Fatalf("%v %q %q", statErr, rc, out.String())
	}
}

func TestAddPrintsTheDepsLabel(t *testing.T) { //nolint:paralleltest // t.Chdir
	all, out := addBazel(t, map[string]string{
		buildBazel: "rattle_library(\n    name = \"lib\",\n)\n",
	})

	reportLabel(out, &all[0], "", yourTarget)

	if !strings.Contains(out.String(), "add \"@rtly_github.com_acme_lib//:lib\" to the deps") {
		t.Fatal(out.String())
	}
}

func TestAddSaysWhatItWroteToBazelrc(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("RTLY_HUB", "https://api.rattlery.dev")
	put(t, "MODULE.bazel", appModule)
	put(t, ".bazelrc", "common --registry=https://mirror.example/bcr\n")

	out := new(bytes.Buffer)

	var res fetch.Result

	res.Name, res.Version = libName, ver100

	err := recordAdd(t.Context(), out, &res)
	if err != nil {
		t.Fatal(err)
	}

	rc := readText(t, ".bazelrc")
	if strings.Contains(rc, "bcr.bazel.build") || !strings.Contains(rc, "mirror.example") ||
		out.String() != "Added to .bazelrc: common --registry=https://rattlery.dev/bcr\n" {
		t.Fatalf("%q %q", rc, out.String())
	}
}

func TestAddWritesTheRegistryOfTheConfiguredHub(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("RTLY_HUB", "http://127.0.0.1:9/")
	put(t, "MODULE.bazel", appModule)

	var res fetch.Result

	res.Name, res.Version = libName, ver100

	err := recordAdd(t.Context(), new(bytes.Buffer), &res)
	if err != nil {
		t.Fatal(err)
	}

	rc := readText(t, ".bazelrc")
	if !strings.HasPrefix(rc, "common --registry=http://127.0.0.1:9/bcr\n") ||
		strings.Contains(rc, "rattlery.dev") {
		t.Fatal(rc)
	}
}

func TestAddWarnsInASubfolderOfAProject(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "MODULE.bazel"), appModule)
	put(t, filepath.Join(root, "sub", "keep"), "")
	t.Chdir(filepath.Join(root, "sub"))

	out := new(bytes.Buffer)

	warnOutsideProject(out)

	if !strings.Contains(out.String(), "Warning: ") ||
		!strings.Contains(out.String(), "starts a new rtly.lock") {
		t.Fatal(out.String())
	}

	out.Reset()
	t.Chdir(root)
	warnOutsideProject(out)

	if out.Len() != 0 {
		t.Fatal(out.String())
	}
}

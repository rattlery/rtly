package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hubkeys"
	"github.com/rattlery/rtly/internal/pack"
)

func TestExactVersionIsKeptAsAPin(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, _, _ := updateFixture(t, time.Hour, provedClaims)

	writeFile(t, "rtly.toml", "dependencies = [\"github.com/acme/lib@^1.0\"]\n")

	_, want, err := planAdd(context.Background(), client, lib100)
	if err != nil || want.rng != "="+ver100 {
		t.Fatal(want, err)
	}
}

func TestAddKeepsGitCleanAndSaysTheProof(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, _, _ := updateFixture(t, time.Hour, provedClaims)

	got, err := os.ReadFile(".rtly/.gitignore")
	if err != nil || string(got) != "*\n" {
		t.Fatal(string(got), err)
	}

	res, err := client.Info(context.Background(), ".", lib100)
	if err != nil {
		t.Fatal(err)
	}

	line, _ := addedLine(context.Background(), client, &res)
	if !strings.HasPrefix(line, lib100+". Proof: ") || !strings.Contains(line, ". Trust: ") ||
		!strings.Contains(line, ". Re-check: ") {
		t.Fatal(line)
	}
}

// runHub points run() at the test hub, keys included, and at an empty project.
func runHub(t *testing.T, served *fetchtest.Hub) {
	t.Helper()
	pointAt(t, served)
	t.Chdir(t.TempDir())
}

// pointAt points run() at the test hub, keys included.
func pointAt(t *testing.T, served *fetchtest.Hub) {
	t.Helper()

	key, err := served.Keys.Hybrid.MarshalText()
	if err != nil {
		t.Fatal(err)
	}

	before := hubkeys.HybridKeyText
	hubkeys.HybridKeyText = string(key)

	t.Cleanup(func() { hubkeys.HybridKeyText = before })
	t.Setenv("RTLY_HUB", served.Server.URL)
	t.Setenv("RTLY_FILES", served.Server.URL)
	t.Setenv("RTLY_CACHE", t.TempDir())
}

func mustRun(t *testing.T, args ...string) string {
	t.Helper()

	code, out, errText := runCLI(t, args...)
	if code != exitOK {
		t.Fatal(args, code, out, errText)
	}

	return out
}

func depTar(t *testing.T, version string) []byte {
	t.Helper()

	return fetchtest.TarManifest(
		t, "module m\n", `{"deps":[{"name":"github.com/acme/leaf","version":"`+version+`"}]}`,
	)
}

func signedHub(t *testing.T, app []byte) *fetchtest.Hub {
	t.Helper()

	return fetchtest.NewImported(t, "acme", "app", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: "", Data: app},
	}, "publish", `{"github":"ada"}`)
}

func projectState(t *testing.T) string {
	t.Helper()

	state := make([]string, 0, 1)

	for _, name := range []string{"rtly.toml", "rtly.lock", pack.ManifestFile, "MODULE.bazel", ".bazelrc"} {
		data, err := os.ReadFile(name) //nolint:gosec // the test project
		state = append(state, name+" "+strconv.FormatBool(err == nil)+" "+string(data)+"\n")
	}

	found, err := filepath.Glob(".rtly/pkgs/*/*/*/*")
	if err != nil {
		t.Fatal(err)
	}

	return strings.Join(state, "") + strings.Join(found, " ")
}

func TestAddOfSeveralNamesIsAllOrNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := signedHub(t, fetchtest.Tar(t))
	served.AddPackage(t, "acme", "other", map[string][]byte{ver100: fetchtest.Tar(t)})
	runHub(t, served)
	writeFile(t, "rtly.toml", "min_tier = \"signed\"\n")
	writeFile(t, "MODULE.bazel", appModule)

	before := projectState(t)
	code, out, errText := runCLI(t, cmdAdd, "github.com/acme/app", "github.com/acme/other")

	if code == exitOK || !strings.Contains(errText, "below the lowest tier") ||
		!strings.Contains(out, "Nothing was added.") || strings.Contains(out, "Added ") {
		t.Fatal(code, out, errText)
	}

	if after := projectState(t); after != before {
		t.Fatal(before, after)
	}

	out = mustRun(t, cmdAdd, "github.com/acme/app")
	if !strings.Contains(out, "Added github.com/acme/app@"+ver100) {
		t.Fatal(out)
	}
}

func leafHub(t *testing.T) {
	t.Helper()

	leaf := map[string]fetchtest.Release{}
	for _, version := range []string{ver100, ver110, "2.0.0"} {
		leaf[version] = fetchtest.Release{
			Time: time.Time{}, Claims: provedClaims,
			Data: fetchtest.TarManifest(t, "module m\n", `{"version":"`+version+`"}`),
		}
	}

	served := fetchtest.NewWith(t, "acme", "leaf", leaf)
	served.AddPackage(t, "acme", "app", map[string][]byte{ver100: depTar(t, ver100)})
	served.AddPackage(t, "acme", "other", map[string][]byte{ver100: depTar(t, ver110)})
	served.AddPackage(t, "acme", "major", map[string][]byte{ver100: depTar(t, "2.0.0")})
	runHub(t, served)
	writeFile(t, "MODULE.bazel", appModule)
}

func TestATypedPinStaysBelowWhatAPackageAsksFor(t *testing.T) { //nolint:paralleltest // t.Chdir
	leafHub(t)
	mustRun(t, cmdAdd, "github.com/acme/leaf@"+ver100)

	out := mustRun(t, cmdAdd, "github.com/acme/other")
	if !strings.Contains(out, "asks for 1.1.0 and you pin it to 1.0.0. rtly takes 1.0.0.") {
		t.Fatal(out)
	}

	mustRun(t, cmdFetch, flagLocked)

	state := projectState(t)
	if !strings.Contains(
		state,
		"name = \"github.com/acme/leaf\"\nmodule = \"rtly_github.com_acme_leaf\"\nversion = \"1.0.0\"",
	) {
		t.Fatal(state)
	}
}

func TestUpdateAndRangesFollowWhatPackagesAskFor(t *testing.T) { //nolint:paralleltest // t.Chdir
	leafHub(t)
	mustRun(t, cmdAdd, "github.com/acme/app")

	out := mustRun(t, cmdUpdate)
	if !strings.Contains(
		out,
		"github.com/acme/leaf stays at 1.0.0, since github.com/acme/app@1.0.0 asks for 1.0.0",
	) {
		t.Fatal(out)
	}

	mustRun(t, cmdAdd, "github.com/acme/leaf@^1.0")

	out = mustRun(t, cmdAdd, "github.com/acme/major")
	if !strings.Contains(out, "github.com/acme/major@1.0.0 asks for 2.0.0. rtly takes 2.0.0.") {
		t.Fatal(out)
	}

	mustRun(t, cmdLock, flagCheck)

	state := projectState(t)
	if !strings.Contains(state, "\"rtly_github.com_acme_leaf\", version = \"2.0.0\"") {
		t.Fatal(state)
	}

	mustRun(t, cmdRemove, "github.com/acme/major")
	mustRun(t, cmdLock)

	state = projectState(t)
	if !strings.Contains(
		state,
		"name = \"github.com/acme/leaf\"\nmodule = \"rtly_github.com_acme_leaf\"\nversion = \"1.1.0\"",
	) {
		t.Fatal(state)
	}
}

func TestFetchWarnsAndLatestKeepsAnExactPin(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: provedClaims, Data: fetchtest.Tar(t)},
		ver110: {Time: time.Time{}, Claims: provedClaims, Data: fetchtest.TarWith(t, "module b\n")},
	})
	served.AddPackage(t, "acme", "other", map[string][]byte{ver100: fetchtest.Tar(t)})
	runHub(t, served)

	out := mustRun(t, cmdAdd, lib100, "github.com/acme/other")
	if !strings.Contains(out, "Added "+lib100) ||
		!strings.Contains(out, "Added github.com/acme/other@") {
		t.Fatal(out)
	}

	out = mustRun(t, cmdUpdate, "--latest", sigName)
	if !strings.Contains(out, "rtly.toml now asks for github.com/acme/lib@="+ver110) {
		t.Fatal(out)
	}

	err := config.SetRange(".", sigName, "="+ver100)
	if err != nil {
		t.Fatal(err)
	}

	out = mustRun(t, cmdFetch)
	if !strings.Contains(out, "Warning: rtly.lock is out of date") {
		t.Fatal(out)
	}
}

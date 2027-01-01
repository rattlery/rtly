package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func windowsHost() context.Context {
	return context.WithValue(context.Background(), machineKey{},
		machine{goos: osWindows, goarch: goarchAMD64, cpuinfo: "", meminfo: ""})
}

func pathHub(t *testing.T, replies map[string]string) *httptest.Server {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		body, found := replies[req.URL.Path]
		if !found {
			resp.WriteHeader(http.StatusNotFound)

			return
		}

		_, err := io.WriteString(resp, body)
		if err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("RTLY_HUB", srv.URL)
	t.Setenv("RTLY_CACHE", t.TempDir())
	t.Chdir(t.TempDir())

	return srv
}

func uuidReplies() map[string]string {
	return map[string]string{
		searchPath: `{"packages":[{"owner":"github.com/acme","name":"uuid",` +
			`"latest":"1.0.0"}],"total":1}`,
		"/v0/packages/github.com/acme/uuid": `{"latest":"1.0.0","versions":[{"version":"1.0.0"}]}`,
	}
}

func TestSearchOfflineKeepsRatingsAnyCase(t *testing.T) { //nolint:paralleltest // t.Chdir
	pathHub(t, uuidReplies())
	online := mustRun(t, cmdSearch, "uuid")

	offline := mustRun(t, cmdSearch, "UUID", flagOffline)
	lacks(t, offline, "Not looked up")
	has(t, online, "github.com/acme/uuid")
	has(t, offline, "github.com/acme/uuid")
}

func TestSearchWithNoNetworkNamesTheSavedOne(t *testing.T) { //nolint:paralleltest // t.Chdir
	srv := pathHub(t, uuidReplies())
	mustRun(t, cmdSearch, "uuid")
	fetchtest.Down(srv)

	code, _, errText := runCLI(t, cmdSearch, "uuid")
	if code != exitNetwork {
		t.Fatal(code, errText)
	}

	has(t, errText, "rtly search uuid --offline")
}

func TestToolchainPinWarnsForAnUnlistedVersion(t *testing.T) { //nolint:paralleltest // t.Chdir
	pathHub(t, map[string]string{
		"/v0/packages/github.com/rattlery/rattle-toolchain": `{"latest":"0.1.1","versions":[{"version":"0.1.1"}]}`,
	})

	code, out, errText := runCLI(t, cmdToolchain, pinCmd, "9.9.9")
	if code != exitOK {
		t.Fatal(code, out, errText)
	}

	has(t, out, "the hub lists no toolchain 9.9.9")
}

func TestDocsOfflineRepeatsWhatWasRead(t *testing.T) { //nolint:paralleltest // t.Chdir
	docsHub(t)
	online := mustRun(t, cmdDocs, docsPkg, "sat_inc")

	has(t, mustRun(t, cmdDocs, docsPkg, "sat_inc", flagOffline), "Adds one.")
	has(t, online, "Adds one.")

	code, _, errText := runCLI(t, cmdDocs, docsPkg, "--readme", flagOffline)
	if code != exitNetwork {
		t.Fatal(code, errText)
	}
}

func TestAProjectWithoutPackagesGetsOneAnswer(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, moduleFile, "module(name = \"app\")\n")

	for name, want := range map[string]int{
		cmdUpdate: exitOK, cmdVerify: exitUsage, cmdLock: exitUsage, cmdFetch: exitUsage,
	} {
		code, _, errText := runCLI(t, name)
		if code != want ||
			!strings.Contains(errText, "rtly add <github.com/owner/name> brings a package in") {
			t.Error(name, code, errText)
		}
	}
}

func TestFetchSaysWhosePackageToAdd(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, moduleFile, "module(name = \"app\")\nbazel_dep(name = \"rattle\")\n")

	code, out, errText := runCLI(t, cmdFetch)
	if code != exitOK {
		t.Fatal(code, errText)
	}

	has(t, out, "Nothing to fetch", "rtly add")

	if strings.Count(out, "\n") != 1 {
		t.Fatal(out)
	}
}

func TestUpdateSaysWhatItKeepsAndItsCost(t *testing.T) { //nolint:paralleltest // t.Chdir
	leaf := map[string]fetchtest.Release{}
	for version, claims := range map[string]string{ver100: provedClaims, ver110: assumedClaims} {
		leaf[version] = fetchtest.Release{
			Time: time.Time{}, Claims: claims,
			Data: fetchtest.TarManifest(t, "module m\n", `{"version":"`+version+`"}`),
		}
	}

	served := fetchtest.NewWith(t, "acme", "leaf", leaf)
	served.AddPackage(t, "acme", "app", map[string][]byte{ver100: depTar(t, ver100)})
	runHub(t, served)
	writeFile(t, moduleFile, appModule)
	mustRun(t, cmdAdd, "github.com/acme/app")

	has(t, mustRun(t, cmdOutdated), "rtly update keeps github.com/acme/leaf as locked")
	has(t, mustRun(t, cmdUpdate), "takes 1.1.0, which weakens a contract (1 change)")
}

func TestRunOnWindowsGivesOneNextStep(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, moduleFile, "module(name = \"app\")\n")
	writeFile(t, buildBazel, "rattle_library(name = \"a\")\n")

	out := rtlyIn(windowsHost(), t, exitUnsupported, cmdRun)
	has(t, out, "this project has no program")
	has(t, out, "rtly init --ci")
	has(t, out, "WSL 2")

	if strings.Count(out, "x86-64 Linux") != 1 {
		t.Error(out)
	}

	writeFile(t, buildBazel, "rattle_binary(name = \"a\")\n")
	lacks(t, rtlyIn(windowsHost(), t, exitUnsupported, cmdBuild), "no program")
}

func TestToolchainInstallOnWindowsGivesTheNextStep(t *testing.T) {
	if runtime.GOOS != osWindows {
		t.Skip("the refusal comes from the real host")
	}

	t.Chdir(t.TempDir())
	t.Setenv("RATTLE_HOME", t.TempDir())

	code, _, errText := runCLI(t, cmdToolchain, "install")
	if code != exitUnsupported {
		t.Fatal(code, errText)
	}

	has(t, errText, "rtly init --ci")
}

func TestInfoOffersNoProgramWhereNoneRuns(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)

	out := rtlyIn(windowsHost(), t, exitOK, cmdInfo, "github.com/acme/lib")
	lacks(t, out, "If it holds a program")
}

func TestNewSaysNothingOfTheFilesItMade(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("RTLY_CACHE", t.TempDir())

	out := rtlyIn(windowsHost(), t, exitOK, cmdNew, "github.com/first/widgets")
	lacks(t, out, "Added to .bazelrc")
	lacks(t, out, "Bazel now keeps")
}

func TestAProgramsAgentsFileSaysHowToRunIt(t *testing.T) {
	t.Chdir(t.TempDir())
	mustRun(t, cmdNew, "myapp", flagBin)

	text := readText(t, "myapp/"+agentsFile)
	has(t, text, "rtly run")
	has(t, text, "rtly build")
	lacks(t, text, "Share a library")
}

func TestInitWithoutARemoteTakesTheHostFromTheName(t *testing.T) {
	t.Chdir(t.TempDir())
	mustRun(t, cmdNew, "github.com/first/widgets")
	t.Chdir("widgets")

	hash := "sha256:" + strings.Repeat("a", 64)
	has(t, mustRun(t, cmdInit, flagToolchain, hash), "Wrote rattlery.json in this folder")
	mustRun(t, cmdInit, "--ci", flagToolchain, hash)

	_, err := os.Stat(".github/workflows")
	if err != nil {
		t.Fatal(err)
	}
}

func TestInitInAnEmptyFolderNamesNoPlatform(t *testing.T) {
	t.Chdir(t.TempDir())

	code, out, errText := runCLI(t, cmdInit)
	if code != exitRefused {
		t.Error(code, errText)
	}

	lacks(t, out+errText, "x86-64 Linux")
	has(t, out+errText, "rtly new")
}

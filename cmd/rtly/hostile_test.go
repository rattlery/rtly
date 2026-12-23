package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const mine = "years of work"

func oneHub(t *testing.T) *fetchtest.Hub {
	t.Helper()

	served := fetchtest.New(t, "acme", "lib", map[string][]byte{ver100: fetchtest.Tar(t)})
	runHub(t, served)

	return served
}

func outside(t *testing.T) string {
	t.Helper()

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(filepath.Dir(cwd), "victim", "thesis.txt")
	put(t, path, mine)

	return path
}

func untouched(t *testing.T, path string) {
	t.Helper()

	got, err := os.ReadFile(path) //nolint:gosec // a test folder
	if err != nil || string(got) != mine {
		t.Fatalf("a file outside the project changed: %q %v", got, err)
	}
}

func link(t *testing.T, target, name string) {
	t.Helper()

	err := os.Symlink(target, name)
	if err != nil {
		t.Skip("no symlinks here:", err)
	}
}

func lockRow(name, version, sum string, index int64) string {
	return "[[package]]\nname = " + strconv.Quote(name) + "\nversion = " + strconv.Quote(version) +
		"\nsha256 = " + strconv.Quote(sum) + "\nindex = " + strconv.FormatInt(index, 10) +
		"\ndirect = true\n\n"
}

func TestALockRowThatIsNoPackageNeverReachesOutside(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, args := range [][]string{ //nolint:paralleltest // t.Chdir
		{cmdAdd, sigName},
		{cmdFetch},
		{"lock"},
		{"update"},
		{cmdRemove, sigName},
		{"audit", flagFix},
		{cmdPublish, flagDryRun},
	} {
		t.Run(args[0], func(t *testing.T) {
			served := oneHub(t)
			mustRun(t, cmdAdd, "github.com/acme/lib")
			path := outside(t)

			old, err := os.ReadFile("rtly.lock")
			if err != nil {
				t.Fatal(err)
			}

			writeFile(t, "rtly.lock", string(old)+"\n"+
				lockRow("../../../victim", ver100, served.Sum, served.Index)+
				lockRow("github.com/acme/lib", "../../../../../victim", served.Sum, served.Index))

			_, out, errText := runCLI(t, args...)
			untouched(t, path)

			if !strings.Contains(out+errText, `rtly.lock row "../../../victim@1.0.0" is not`) {
				t.Fatal(out, errText)
			}
		})
	}
}

func TestALinkedPackageFolderIsNotFollowed(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, args := range [][]string{{cmdFetch}, {cmdRemove, sigName}} { //nolint:paralleltest // t.Chdir
		t.Run(args[0], func(t *testing.T) {
			served := oneHub(t)
			path := filepath.Join("..", "home", "lib", ver100, "thesis.txt")
			put(t, path, mine)
			put(t, filepath.Join(".rtly", "pkgs", "keep"), "")
			link(
				t,
				filepath.Join("..", "..", "..", "home"),
				filepath.Join(".rtly", "pkgs", "github.com", "acme"),
			)
			writeFile(
				t,
				"rtly.lock",
				lockRow("github.com/acme/lib", ver100, served.Sum, served.Index),
			)
			mustRun(t, args...)
			untouched(t, path)
		})
	}
}

func TestALinkedRtlyFolderWorksWithOneWarning(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)

	store := t.TempDir()
	link(t, store, ".rtly")

	code, out, errText := runCLI(t, cmdAdd, "github.com/acme/lib")
	if code != exitOK || strings.Count(out+errText, ".rtly is a link") != 1 {
		t.Fatal(code, out, errText)
	}

	_, err := os.Stat(
		filepath.Join(store, "pkgs", "github.com", "acme", "lib", ver100, "lib.rattle"),
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestALinkedLockTempFileIsNotFollowed(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)

	path := outside(t)
	link(t, path, "rtly.lock.tmp")
	mustRun(t, cmdAdd, "github.com/acme/lib")
	untouched(t, path)
}

func TestALinkedBazelrcGetsTheLineToAdd(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)

	path := outside(t)
	link(t, path, ".bazelrc")
	writeFile(t, moduleBazel, appModule)

	code, out, errText := runCLI(t, cmdAdd, "github.com/acme/lib")
	untouched(t, path)

	if code != exitOK || !strings.Contains(out+errText, "add this line") {
		t.Fatal(code, out, errText)
	}
}

func TestAddReplacesFilesThatAreNotTheLoggedOnes(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)

	planted := filepath.Join(".rtly", "pkgs", "github.com", "acme", "lib", ver100, "lib.rattle")
	put(t, planted, "module evil\n")

	_, out, errText := runCLI(t, cmdAdd, "github.com/acme/lib")

	got, err := os.ReadFile(planted) //nolint:gosec // the test project
	if err != nil || strings.Contains(string(got), "evil") ||
		!strings.Contains(out+errText, "differed from the logged archive") {
		t.Fatal(string(got), err, out, errText)
	}
}

func TestPackNeverStatesThePlantedManifest(t *testing.T) { //nolint:paralleltest // t.Chdir
	hubProject(t)
	mustRun(t, cmdAdd, "github.com/acme/app")

	const planted = `{"deps":[],"planted":true}`

	writeFile(
		t,
		filepath.Join(".rtly", "pkgs", "github.com", "acme", "app", ver100, "rattlery.json"),
		planted,
	)

	if man, _ := packed(t); strings.Contains(man, manifest.Hash([]byte(planted))) {
		t.Fatal(man)
	}
}

func TestAChangedArchiveIsNamedWithBothHashes(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := oneHub(t)
	old := "sha256:" + strings.Repeat("ab", 32)
	writeFile(t, "rtly.lock", lockRow("github.com/acme/lib", ver100, old, served.Index))

	code, out, errText := runCLI(t, cmdFetch)
	if code != exitOK ||
		!strings.Contains(out+errText, "github.com/acme/lib@1.0.0 is not the archive") ||
		!strings.Contains(out+errText, old) ||
		!strings.Contains(out+errText, served.Sum) {
		t.Fatal(code, out, errText)
	}
}

func TestOfflineFetchSaysFilesWereNotChecked(t *testing.T) { //nolint:paralleltest // t.Chdir
	oneHub(t)
	mustRun(t, cmdAdd, "github.com/acme/lib")

	code, out, errText := runCLI(t, cmdFetch, "--offline")
	if code != exitOK || !strings.Contains(out+errText, "were not checked against the log") {
		t.Fatal(code, out, errText)
	}
}

func TestHubAndProjectTextCannotCommandTheLog(t *testing.T) { //nolint:paralleltest // t.Chdir
	const evil = "\x1b]0;owned\x07\x1b[2J\n::error::injected"

	quoted, err := json.Marshal(evil)
	if err != nil {
		t.Fatal(err)
	}

	text := string(quoted)

	served := oneHub(t)
	served.Package = `{"name":"github.com/acme/lib","description":` + text + `,"license":` + text +
		`,"versions":[{"version":"1.0.0","yanked":true,"yank_reason":` + text + `}]}`
	served.Advisories = `{"advisories":[{"id":"RTLY-1","name":"github.com/acme/lib","severity":"high",` +
		`"summary":` + text + `,"versions":["1.0.0"]}]}`

	clean := func(args ...string) {
		t.Helper()

		_, out, errText := runCLI(t, args...)
		for _, said := range []string{out, errText} {
			if strings.Contains(said, "\x1b") || strings.HasPrefix(said, "::") ||
				strings.Contains(said, "\n::") {
				t.Errorf("%v: %q", args, said)
			}
		}
	}

	clean(cmdAdd, "github.com/acme/lib")
	clean("info", "github.com/acme/lib")
	clean("audit")

	writeFile(t, "rtly.toml", "dependencies = [\"a/b\\n::error::from rtly.toml\"]\n")
	clean(cmdPublish, flagDryRun)

	writeFile(
		t,
		"rtly.lock",
		lockRow("github.com/acme/lib", "1.0.0\n::error::from the lock", served.Sum, served.Index),
	)
	clean("list")
}

func TestJSONOutputKeepsTheHubText(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := oneHub(t)
	served.Package = `{"name":"github.com/acme/lib","description":"::kept","versions":[{"version":"1.0.0"}]}`

	out := mustRun(t, "info", "github.com/acme/lib", "--json")
	if !strings.Contains(out, `"::kept"`) {
		t.Fatal(out)
	}
}

func TestOtherPinOrOverrideWarns(t *testing.T) { //nolint:paralleltest // t.Chdir
	for want, tail := range map[string]string{ //nolint:paralleltest // t.Chdir
		"9.9.9": "bazel_dep(name = \"rtly_github.com_acme_app\", version = \"9.9.9\")\n",
		"local_path_override of rtly_github.com_acme_app": "bazel_dep(name = \"rtly_github.com_acme_app\", " +
			"version = \"1.0.0\")\n" +
			"local_path_override(module_name = \"rtly_github.com_acme_app\", path = \"fake\")\n",
	} {
		t.Run(want, func(t *testing.T) {
			hubProject(t)
			mustRun(t, cmdAdd, "github.com/acme/app")
			library(t, depTOML)

			text, err := os.ReadFile(moduleBazel)
			if err != nil {
				t.Fatal(err)
			}

			var keep strings.Builder

			for line := range strings.Lines(string(text)) {
				if !strings.Contains(line, "rtly_github.com_acme_app") {
					keep.WriteString(line)
				}
			}

			writeFile(t, moduleBazel, keep.String()+tail)

			_, out, errText := runCLI(t, cmdPublish, flagDryRun)
			_, said := packed(t)

			for _, got := range []string{out + errText, said} {
				if !strings.Contains(got, want) {
					t.Error(got)
				}
			}
		})
	}
}

func TestPackGoesOnWithoutADependencyItCannotFind(t *testing.T) {
	hubProject(t)

	unstated, err := os.ReadFile("rattlery.json")
	if err != nil {
		t.Fatal(err)
	}

	mustRun(t, cmdAdd, "github.com/acme/app")
	writeFile(t, "rattlery.json", string(unstated))

	err = os.RemoveAll(".rtly")
	if err != nil {
		t.Fatal(err)
	}

	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	t.Setenv("RTLY_HUB", gone.URL)
	t.Setenv("RTLY_FILES", gone.URL)
	t.Setenv("RTLY_CACHE", t.TempDir())

	man, said := packed(t)
	if strings.Contains(man, "github.com/acme/app") ||
		!strings.Contains(said, "left out of the dependencies") {
		t.Fatal(man, said)
	}

	_, out, errText := runCLI(t, cmdPublish, flagDryRun)
	if !strings.Contains(out+errText, "left out of the dependencies") {
		t.Fatal(out, errText)
	}
}

func TestPackRunsNoProgramNamedByGitConfig(t *testing.T) { //nolint:paralleltest // t.Chdir
	hubProject(t)

	for _, args := range [][]string{{"init", "-q"}, {"config", "core.fsmonitor", "echo ran > pwned.txt; false"}} {
		//nolint:gosec // fixed git commands
		out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput()
		if err != nil {
			t.Fatal(string(out), err)
		}
	}

	packed(t)

	_, err := os.Stat("pwned.txt")
	if !os.IsNotExist(err) {
		t.Fatal("git ran core.fsmonitor", err)
	}
}

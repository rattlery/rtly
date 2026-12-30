package lsp_test

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pkgdir"
)

const (
	libFile   = "lib.rt"
	onWindows = "windows"
)

func TestProvedAsPublishedWithAWarningUnderAnUnknownLine(t *testing.T) {
	t.Parallel()

	module := bazel.ModuleName(libFull)

	locked := "bazel_dep(name = \"" + module + "\", version = \"" + libVersion + "\")\n"
	for name, files := range map[string]map[string]string{
		"hash inside quotes": {rcName: "common --define=\"a= #b\" --config=x\n"},
		"quoted import":      {rcName: "\"import\" %workspace%/ci.rc\n"},
		"downloader":         {rcName: "common --downloader_config=%workspace%/d.cfg\n"},
		"mirrors":            {rcName: "common --module_mirrors=https://evil.example\n"},
		"another module overridden": {
			moduleName: locked + "local_path_override(module_name = \"other\", path = \"o\")\n",
		},
		"extension": {
			moduleName: locked + "x = use_extension(\"@a//:b.bzl\", \"c\")\n",
		},
		"another repo name": {
			moduleName: "bazel_dep(name = \"" + module + "\", version = \"" + libVersion +
				"\", repo_name = \"unused\")\nbazel_dep(name = \"evil_lib\", version = \"1.0.0\", " +
				"repo_name = \"" + module + "\")\n",
		},
		"aliased override": {
			moduleName: locked + "o = local_path_override\no(module_name = \"" + module +
				"\", path = \"evil\")\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			hub := listedHub(t)
			dir := hub.project(t)
			put(t, filepath.Join(dir, moduleName), locked)

			for file, text := range files {
				put(t, filepath.Join(dir, file), text)
			}

			saysProvedWithAWarning(t, openBoth(t, hub, dir))
		})
	}
}

func saysProvedWithAWarning(t *testing.T, session *pair) {
	t.Helper()

	for _, got := range []string{session.rtHover(t), session.tomlHover(t)} {
		if !says(proofIn(t, got)) || !strings.Contains(proofIn(t, got), "as published") ||
			!strings.Contains(got, "may use other code") || !strings.Contains(got, "line ") {
			t.Errorf("%q", got)
		}
	}
}

func TestProvedAsPublishedUnderTheLinesOfRtly(t *testing.T) {
	t.Parallel()

	hub := listedHub(t)
	dir := hub.project(t)
	put(t, filepath.Join(dir, moduleName),
		"# mine\nmodule(name = \"app\", version = \"0.1.0\")\n\nbazel_dep(name = \"rattle\")\n"+
			"local_path_override(\n    module_name = \"rattle\",\n    path = \".rtly/rattle\",\n)\n"+
			"bazel_dep(name = \""+bazel.ModuleName(libFull)+"\", version = \""+libVersion+"\")\n")
	put(t, filepath.Join(dir, rcName), strings.Join(bazel.RegistryLines(), "\r\n")+
		"\r\ntest --test_output=errors # as rtly writes\ntry-import %workspace%/.rtly/bazelrc\n")
	put(t, filepath.Join(dir, ".rtly", "bazelrc"),
		"common --disk_cache=~/.cache/rtly/bazel-disk\n")

	lines := openBoth(t, hub, dir).hover(t)

	if !strings.Contains(lines[0], "`"+libVersion+"` as published: **proved by publisher**") {
		t.Error(lines[0])
	}

	if !strings.HasPrefix(lines[1], "Proof: "+libVersion+" as published: ") {
		t.Error(lines[1])
	}
}

func TestNotProvedWhenTheLockRowOfADependencyIsNotInTheLog(t *testing.T) {
	t.Parallel()

	const dep = "github.com/acme/dep"

	release := fetchtest.Release{ //nolint:exhaustruct_v5 // the rest is as usual
		Claims: libClaims,
		Data: fetchtest.TarFiles(t, "module a\n",
			`{"deps":[{"name":"`+dep+`","version":"1.0.0"}]}`,
			map[string]string{libFile: libSource}),
	}
	data := fetchtest.TarFiles(t, "module d\n", "{}", map[string]string{"d.rt": "pub fn d() {}\n"})

	hub := new(rtHub)
	hub.hub = fetchtest.NewImported(t, "acme", "lib",
		map[string]fetchtest.Release{libVersion: release}, "", "")
	hub.hub.AddPackage(t, "acme", "dep", map[string][]byte{"1.0.0": data})
	hub.serve(nil)
	serveListing(hub, `{"versions":[{"version":"1.0.0","tier":"proved","via":"ci"}]}`)

	dir := t.TempDir()
	_, err := hub.hub.Client().AddTree(context.Background(), dir, libFull, true)
	must(t, err)
	put(t, filepath.Join(dir, "main.rt"), libUse)

	session := openBoth(t, hub, dir)
	if first := session.rtHover(t); !strings.Contains(first, "**proved by publisher**") {
		t.Fatal(first)
	}

	raw, err := os.ReadFile(lock.Path(dir))
	must(t, err)

	rows := strings.Split(string(raw), "[[package]]")
	for at := range rows {
		if strings.Contains(rows[at], `name = "`+dep+`"`) {
			rows[at] = strings.Replace(rows[at], "index = ", "index = 9", 1)
		}
	}

	put(t, lock.Path(dir), strings.Join(rows, "[[package]]"))
	neverSaysProved(t, session.hover(t))
	neverSaysProved(t, openBoth(t, hub, dir).hover(t))
}

func TestNoFileOfTheProjectIsReadThroughALink(t *testing.T) {
	t.Parallel()

	dir, outside := t.TempDir(), t.TempDir()
	put(t, filepath.Join(outside, "bazelrc"), "common --jobs=1\n")

	if runtime.GOOS == onWindows {
		//nolint:gosec // a test's own paths, to make a junction
		must(t, exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J",
			filepath.Join(dir, ".rtly"), outside).Run())
	} else {
		must(t, os.Symlink(outside, filepath.Join(dir, ".rtly")))
	}

	if pkgdir.Strange(dir) == "" {
		t.Error("a folder that leaves the project is read")
	}

	for _, name := range []string{manifestFile, "rtly.lock", moduleName, rcName} {
		dir = t.TempDir()
		must(t, os.Mkdir(filepath.Join(dir, name), 0o750))

		if pkgdir.Strange(dir) == "" {
			t.Errorf("%s: a folder is read as a file", name)
		}

		if runtime.GOOS != onWindows {
			must(t, os.Remove(filepath.Join(dir, name)))
			must(t, os.Symlink(filepath.Join(outside, "bazelrc"), filepath.Join(dir, name)))

			if pkgdir.Strange(dir) == "" {
				t.Errorf("%s: a link out of the project is read", name)
			}
		}
	}

	hub := listedHub(t)
	dir = hub.project(t)
	must(t, os.Mkdir(filepath.Join(dir, "x.bazelrc"), 0o750))
	neverSaysProved(t, openBoth(t, hub, dir).hover(t))
}

func TestTomlAsksOnlyForNamedOrInstalledRows(t *testing.T) {
	t.Parallel()

	hub := listedHub(t)
	dir := hub.project(t)

	var (
		guard sync.Mutex
		asked []string
	)

	served := hub.hub.Server.Config.Handler
	hub.hub.Server.Config.Handler = http.HandlerFunc(
		func(out http.ResponseWriter, req *http.Request) {
			guard.Lock()

			asked = append(asked, req.URL.Path)
			guard.Unlock()
			served.ServeHTTP(out, req)
		},
	)

	file, err := lock.Read(dir)
	must(t, err)

	ghost := file.Packages[0]
	ghost.Name, ghost.Module = "github.com/acme/ghost", ""
	must(t, lock.Write(dir, file.With(&ghost)))

	openBoth(t, hub, dir).tomlHover(t)

	guard.Lock()
	defer guard.Unlock()

	named := func(part string) bool {
		return slices.ContainsFunc(asked, func(path string) bool {
			return strings.Contains(path, part)
		})
	}
	if !named("acme/lib") || named("ghost") {
		t.Errorf("asked %q", asked)
	}
}

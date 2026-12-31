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
	"time"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/lsp"
)

type pair struct {
	session   *editor
	tomlWhere map[string]any
	rt        string
}

func openBoth(t *testing.T, hub *rtHub, dir string) *pair {
	t.Helper()

	text := "dependencies = [\"" + libFull + "@^1.0\"]\n"
	put(t, filepath.Join(dir, manifestFile), text)

	session := start(t, func(server *lsp.Server) {
		lsp.ServeToml(server, hub.client)
		server.ServeRattle(t.Context(), hub.client)
	})
	session.initialize(map[string]any{})

	deps := uriOf(filepath.Join(dir, manifestFile))
	uri := session.view(dir)
	session.notify("textDocument/didOpen", open(deps, text))

	return &pair{session: session, rt: uri, tomlWhere: at(deps, 0, 25)}
}

func (p *pair) tomlHover(t *testing.T) string {
	t.Helper()

	return p.until(
		t,
		p.tomlWhere,
		func(got string) bool { return !strings.Contains(got, "Reading the") },
	)
}

func (p *pair) until(t *testing.T, where map[string]any, done func(string) bool) string {
	t.Helper()

	got := ask(t, p.session, where)
	for deadline := time.Now().Add(patient); !done(got) && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)

		got = ask(t, p.session, where)
	}

	return got
}

func (p *pair) rtHover(t *testing.T) string {
	t.Helper()

	return p.until(
		t,
		at(p.rt, 2, 4),
		func(got string) bool { return !strings.Contains(got, "Reading the proof") },
	)
}

func proofIn(t *testing.T, hover string) string {
	t.Helper()

	_, after, found := strings.Cut(hover, `\n---\n\n`)
	if !found {
		_, after, found = strings.Cut(hover, `\n\n`)
	}

	if !found {
		t.Fatalf("no proof line in %q", hover)
	}

	line, _, _ := strings.Cut(after, `\n\n`)
	line, _, _ = strings.Cut(line, `"`)

	return line
}

// hover gives the proof lines of the .rt hover and of the rtly.toml hover.
func (p *pair) hover(t *testing.T) []string {
	t.Helper()

	code := p.rtHover(t)

	return []string{proofIn(t, code), proofIn(t, p.tomlHover(t))}
}

func says(line string) bool {
	return slices.ContainsFunc(
		[]string{"Proved", "proved, says", "proved at import", "claim proved", "package list"},
		func(word string) bool { return strings.Contains(line, word) },
	)
}

func listedHub(t *testing.T) *rtHub {
	t.Helper()

	hub := newRtHub(t, "")
	serveListing(hub, `{"license":"MIT","versions":[{"version":"1.0.0","tier":"proved","via":"ci",`+
		`"recheck":{"status":"done","proved":3,"total":3}}]}`)

	return hub
}

func serveListing(hub *rtHub, body string) {
	served := hub.hub.Server.Config.Handler
	hub.hub.Server.Config.Handler = http.HandlerFunc(
		func(out http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/v0/packages/"+libFull {
				_, _ = out.Write([]byte(body)) //nolint:errcheck // the client reads it

				return
			}

			served.ServeHTTP(out, req)
		},
	)
}

func neverSaysProved(t *testing.T, lines []string) {
	t.Helper()

	for _, line := range lines {
		if !strings.Contains(line, "Proof not known") || says(line) {
			t.Errorf("%q", line)
		}
	}
}

func installed(dir string) string {
	return filepath.Join(dir, ".rtly", "pkgs", "github.com", "acme", "lib", libVersion)
}

func must(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func TestBothHoversSayProvedWhenNothingDiffers(t *testing.T) {
	t.Parallel()

	hub := listedHub(t)

	lines := openBoth(t, hub, hub.project(t)).hover(t)

	if !strings.Contains(lines[0], "proved, says its publisher**") {
		t.Error(lines[0])
	}

	if !strings.Contains(lines[1], "not re-checked · from Rattlery's package list") {
		t.Error(lines[1])
	}
}

func TestBothHoversSayProvedByRecheckAlsoOffline(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	hub.cache, hub.state = t.TempDir(), t.TempDir()
	dir := hub.project(t)
	hub.recheck(t, "sure", "open", "twice")

	for _, offline := range []bool{false, true} {
		hub.offline.Store(offline)

		lines := openBoth(t, hub, dir).hover(t)

		if !strings.Contains(lines[0], "**Proved in 1.0.0** · re-checked by Rattlery") {
			t.Error(offline, lines[0])
		}

		if !strings.Contains(lines[1], "**Every listed claim proved** · re-checked by Rattlery") {
			t.Error(offline, lines[1])
		}
	}
}

func TestBothHoversSayOnlyThatAVersionIsDisputed(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	serveListing(hub, `{"versions":[{"version":"1.0.0","tier":"proved","via":"ci",`+
		`"disputed":"wrong sums","recheck":{"status":"done","proved":3,"total":3}}]}`)

	for _, line := range openBoth(t, hub, hub.project(t)).hover(t) {
		if !strings.Contains(line, "1.0.0 is disputed:** wrong sums") || says(line) ||
			strings.Contains(line, "✓") || strings.Contains(line, "re-checked") {
			t.Error(line)
		}
	}
}

func TestTomlHoverNamesThePackageListWhereNoVerdictProvesAll(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	hub.state = t.TempDir()
	dir := hub.project(t)
	hub.recheck(t, "sure")

	lines := openBoth(t, hub, dir).hover(t)

	if !strings.Contains(lines[1], "**Re-checked by Rattlery** · from its package list") {
		t.Error(lines[1])
	}
}

func TestNotProvedWhenTheLockNamesAnotherArchive(t *testing.T) {
	t.Parallel()

	hub := listedHub(t)
	hub.hub.AddPackage(t, "acme", "evil", map[string][]byte{
		libVersion: fetchtest.TarFiles(
			t,
			"module evil\n",
			"{}",
			map[string]string{libFile: libSource},
		),
	})

	dir, other := hub.project(t), t.TempDir()
	_, err := hub.hub.Client().Add(context.Background(), other, "github.com/acme/evil")
	must(t, err)

	mine, err := lock.Read(dir)
	must(t, err)

	theirs, err := lock.Read(other)
	must(t, err)

	raw, err := os.ReadFile(lock.Path(dir))
	must(t, err)
	put(
		t,
		lock.Path(dir),
		strings.Replace(string(raw), mine.Packages[0].SHA256, theirs.Packages[0].SHA256, 1),
	)
	must(t, os.RemoveAll(installed(dir)))
	must(t, os.CopyFS(installed(dir),
		os.DirFS(filepath.Join(other, ".rtly", "pkgs", "github.com", "acme", "evil", libVersion))))

	neverSaysProved(t, openBoth(t, hub, dir).hover(t))
}

func TestNotProvedWhenNothingIsInstalled(t *testing.T) {
	t.Parallel()

	hub := listedHub(t)
	dir := hub.project(t)
	must(t, os.RemoveAll(filepath.Join(dir, ".rtly", "pkgs")))

	got := openBoth(t, hub, dir).tomlHover(t)
	if line := proofIn(t, got); !strings.Contains(line, "not known") {
		t.Error(line)
	}
}

func TestNotKnownWhereThePackageIsReplaced(t *testing.T) {
	t.Parallel()

	for name, change := range replacements() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			hub := listedHub(t)
			dir := hub.project(t)
			change(t, dir)

			neverSaysProved(t, openBoth(t, hub, dir).hover(t))
		})
	}
}

func replacements() map[string]func(*testing.T, string) {
	files := func(all map[string]string) func(*testing.T, string) {
		return func(t *testing.T, dir string) {
			t.Helper()

			for name, text := range all {
				put(t, filepath.Join(dir, name), text)
			}
		}
	}

	name := bazel.ModuleName(libFull)

	return map[string]func(*testing.T, string){
		"override_module": files(map[string]string{
			rcName: "common --override_module=" + name + "=/elsewhere\n",
		}),
		"override_repository": files(map[string]string{
			rcName: "build --override_repository " + name + "+=/elsewhere\n",
		}),
		"imported rc": files(map[string]string{
			rcName:         "import %workspace%/more.bazelrc\n",
			"more.bazelrc": "common --override_module=" + name + "=/elsewhere\n",
		}),
		"after a hash inside quotes": files(map[string]string{
			rcName: "common --define=\"a= #b\" --override_module=" + name + "=/elsewhere\n",
		}),
		"unreadable rc": func(t *testing.T, dir string) {
			t.Helper()
			must(t, os.Mkdir(filepath.Join(dir, rcName), 0o750))
		},
		"joined flag": files(map[string]string{
			rcName: "common --override_mod\\\nule=" + name + "=/elsewhere\n",
		}),
		"included module file": func(t *testing.T, dir string) {
			t.Helper()

			put(t, filepath.Join(dir, moduleName), "module(name = \"app\")\nbazel_dep(name = \""+
				name+"\", version = \""+libVersion+"\")\ninclude(\"//:more.MODULE.bazel\")\n")
			put(t, filepath.Join(dir, "more.MODULE.bazel"),
				"local_path_override(module_name = \""+name+"\", path = \"/elsewhere\")\n")
		},
		"another pin": files(map[string]string{
			moduleName: "bazel_dep(name = \"" + name + "\", version = \"0.9.0\")\n",
		}),
	}
}

func TestProvedAsPublishedWithAWarningWhereItCannotBeTold(t *testing.T) {
	t.Parallel()

	for test, change := range map[string]func(*testing.T, string){
		"no pin": func(t *testing.T, dir string) {
			t.Helper()
			put(t, filepath.Join(dir, moduleName), "module(name = \"app\")\n")
		},
	} {
		t.Run(test, func(t *testing.T) {
			t.Parallel()

			hub := listedHub(t)
			dir := hub.project(t)
			change(t, dir)

			session := openBoth(t, hub, dir)
			for _, got := range []string{session.rtHover(t), session.tomlHover(t)} {
				if !says(proofIn(t, got)) || !strings.Contains(got, "may use other code") {
					t.Errorf("%q", got)
				}
			}
		})
	}
}

func TestNotProvedThroughALink(t *testing.T) {
	t.Parallel()

	hub := listedHub(t)
	dir := hub.project(t)
	moved := filepath.Join(t.TempDir(), "moved")
	must(t, os.Rename(installed(dir), moved))

	if runtime.GOOS == onWindows {
		//nolint:gosec // a test's own paths, to make a junction
		must(
			t,
			exec.CommandContext(t.Context(), "cmd", "/c", "mklink", "/J", installed(dir), moved).
				Run(),
		)
	} else {
		must(t, os.Symlink(moved, installed(dir)))
	}

	session := openBoth(t, hub, dir)
	toml := proofIn(t, session.tomlHover(t))

	if rt := session.rtHover(t); says(rt) || !strings.Contains(toml, "not known") {
		t.Error(rt, toml)
	}
}

func TestNotProvedAfterAChangeWithTheSameSizeAndTime(t *testing.T) {
	t.Parallel()

	hub := listedHub(t)
	dir := hub.project(t)
	session := openBoth(t, hub, dir)

	first := session.hover(t)[0]
	if !strings.Contains(first, "proved, says its publisher**") {
		t.Fatal(first)
	}

	path := filepath.Join(installed(dir), libFile)
	info, err := os.Stat(path)
	must(t, err)
	must(t, os.Chmod(path, 0o600))
	put(t, path, strings.Replace(libSource, "n < 10", "n < 99", 1))
	must(t, os.Chtimes(path, info.ModTime(), info.ModTime()))

	neverSaysProved(t, session.hover(t))
}

func TestNoControlOrBidiCharacterIsShown(t *testing.T) {
	t.Parallel()

	const hidden = "\U0000202e\U00002066"

	hub := listedHub(t)
	dir := hub.project(t)
	path := filepath.Join(installed(dir), libFile)
	must(t, os.Chmod(path, 0o600))
	put(t, path, strings.Replace(libSource, "n < 10", "n < 10 /* "+hidden+" */", 1))

	got := openBoth(t, hub, dir).rtHover(t)
	if !strings.Contains(got, "ensures") || strings.ContainsAny(got, hidden) {
		t.Errorf("%q", got)
	}
}

func TestOnlyATrustedFolderNamesAHost(t *testing.T) {
	t.Parallel()

	for name, params := range map[string]map[string]any{
		"unsaid":    {},
		saidTrusted: {initOptions: map[string]any{saidTrusted: true}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			hub := newRtHub(t, "")
			dir := hub.project(t)

			var (
				guard sync.Mutex
				asked []string
			)

			connect := func(dir string) (*fetch.Client, error) {
				guard.Lock()
				defer guard.Unlock()

				asked = append(asked, dir)

				return hub.client(dir)
			}

			session := start(
				t,
				func(server *lsp.Server) { server.ServeRattle(t.Context(), connect) },
			)
			session.initialize(params)
			session.read(session.view(dir), libUse, "sure(1)")

			guard.Lock()
			defer guard.Unlock()

			named := slices.ContainsFunc(asked, func(dir string) bool { return dir != "" })
			if len(asked) == 0 || named != (name == saidTrusted) {
				t.Errorf("asked with %q", asked)
			}
		})
	}
}

func TestAnUntrustedChildTakesNoMirrorOfTheProject(t *testing.T) {
	t.Setenv(fakeEnv, "say")
	t.Setenv("RTLY_MIRROR", "")
	must(t, os.Unsetenv("RTLY_MIRROR"))
	t.Setenv("RTLY_FILES", "")
	must(t, os.Unsetenv("RTLY_FILES"))

	session := start(t, runs)
	session.initialize(map[string]any{})

	got := session.audit(uriOf(filepath.Join(project(t), "src")))
	if got.Mirror != fetch.DefaultMirrorURL {
		t.Errorf("%q", got.Mirror)
	}
}

package lsp_test

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lsp"
)

const packagesKey = "packages"

func (e *editor) once(uri, typed string) string {
	e.t.Helper()

	e.notify("textDocument/didChange", map[string]any{
		textDocument: map[string]any{uriKey: uri, verKey: 2},
		changes:      []any{map[string]any{textKey: typed}},
	})
	e.published(uri)

	return text(e.t, e.result(completed, at(uri, 0, len(typed))))
}

func TestTomlTheFirstAskHasItems(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	session := world.editor(t, map[string]any{})
	uri := session.opened(world.project(t, direct), direct).uri

	has(t, "name", session.once(uri, "dependencies = [\"wid"), widgets)
}

func TestTomlAnEmptyStringOffersPackages(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	session := world.editor(t, map[string]any{})
	uri := session.opened(world.project(t, direct), direct).uri

	has(t, "empty", session.once(uri, "dependencies = [\""), widgets)
}

func TestTomlAHalfTypedNameIsNotWarned(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	session := world.editor(t, map[string]any{})
	uri := session.opened(world.project(t, direct), direct).uri

	session.notify("textDocument/didChange", map[string]any{
		textDocument: map[string]any{uriKey: uri, verKey: 2},
		changes:      []any{map[string]any{textKey: "dependencies = [\"" + acme + "/wid\"]\n"}},
	})

	lacks(t, "half typed", text(t, session.published(uri)), "not in rtly.lock")
}

func TestTomlAPinnedRangeNamesNoNewestInIt(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	toml := "dependencies = [\"" + widgets + "@=1.0.0\"]\n"
	got, _, _ := look(t, world, world.project(t, toml), toml)

	has(t, "pinned", got.hover, "1.0.0 is newest in `=1.0.0`, 2.0.0 outside it")
	lacks(t, "pinned", got.hover, "1.1.0 is")
}

func TestTomlTheHoverSaysTheHubCannotBeReached(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	toml := "dependencies = [\"" + acme + "/unlocked\"]\n"
	dir := world.project(t, toml)
	fetchtest.Down(world.hub.Server)

	got, _, _ := look(t, world, dir, toml)

	has(t, "down", got.hover, "newer versions not known")
}

func TestTomlAnOfflineFixKeepsTheRange(t *testing.T) {
	world := newWorld(t)
	dir := world.project(t, direct)
	look(t, world, dir, direct)
	t.Setenv(agent.OfflineEnv, "1")
	world.wrap(func(http.ResponseWriter, *http.Request) bool {
		t.Error("asked the hub")

		return false
	})

	got, _, _ := look(t, world, dir, direct)

	has(t, "offline", got.fixes, "Update "+widgets+" to 1.1.0, inside the range\"")
	lacks(t, "offline", got.fixes, "pin it in rtly.toml")
}

func TestAddSaysThatTheFolderBuildsNothing(t *testing.T) {
	t.Setenv(fakeEnv, "say")

	session := start(t, lsp.Commands)
	session.initialize(map[string]any{})

	for _, dry := range []bool{true, false} {
		got := text(t, session.result(executeCommand, command(lsp.CommandAdd, map[string]any{
			folderKey: uriOf(project(t)), "dryRun": dry, packagesKey: []string{widgets},
		})))
		has(t, "warnings", got, "warnings", moduleName, "rtly new")
	}
}

func TestAFailedCommandSaysRtlysLastLine(t *testing.T) {
	t.Setenv(fakeEnv, "network")
	t.Setenv(agent.OfflineEnv, "1")

	session := start(t, lsp.Commands)
	session.initialize(map[string]any{})

	answer, code := session.call(executeCommand, command(lsp.CommandAudit, map[string]any{
		folderKey: uriOf(filepath.Join(project(t), "src")),
	}))

	got, err := json.Marshal(answer["error"])
	if err != nil || code == 0 ||
		!strings.Contains(string(got), `"message":"audit needs the network`) {
		t.Fatalf("%d %s", code, got)
	}

	has(t, "setting", string(got), "rattlery.offline")
	lacks(t, "plain", string(got), "exit status", "first line")
}

func TestTomlAHintNamesTheVersionThatIsWrong(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	got, _, _ := look(t, world, world.project(t, direct), direct)

	has(t, "hint", got.hints, "1.0.0: deprecated", ". 1.1.0 available, 2.0.0 outside the range")
}

func TestTomlHoverSaysTheClaimsAreNotChecked(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	got, _, _ := look(t, world, world.project(t, direct), direct)

	has(t, "hover", got.hover, "from Rattlery's package list")
}

func TestTomlHoverNeverSaysProvedUnderAnOverride(t *testing.T) {
	t.Parallel()

	for name, override := range map[string]func(string) error{
		"rtly override": func(dir string) error {
			local := t.TempDir()
			put(t, filepath.Join(local, moduleName), "module(name = \"acme__widgets\")\n")

			return bazel.SetLocal(dir, widgets, local, nil)
		},
		moduleName: func(dir string) error {
			put(t, filepath.Join(dir, moduleName),
				"local_path_override(module_name = \""+bazel.ModuleName(widgets)+
					"\", path = \"../mine\")\n")

			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			world := newWorld(t)
			dir := world.project(t, direct)
			put(t, filepath.Join(dir, moduleName), "module(name = \"app\")\n")

			err := bazel.Add(dir, widgets, "1.0.0")
			if err != nil {
				t.Fatal(err)
			}

			err = override(dir)
			if err != nil {
				t.Fatal(err)
			}

			got, _, _ := look(t, world, dir, direct)

			has(t, "hover", got.hover, "**Proof not known**")
			lacks(t, "hover", got.hover, "Proved")
		})
	}
}

func TestTomlHoverNeverSaysProvedOnceFilesDiffer(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	dir := world.project(t, direct)
	got, session, uri := look(t, world, dir, direct)
	has(t, "before", got.hover, "Proved, says its publisher")

	folder := graph.Folder(dir, widgets, "1.0.0")
	put(t, filepath.Join(folder, "added.rt"), "changed\n")

	again := func() string { return ask(t, session, at(uri, 0, 25)) }
	lacks(t, "at once", again(), "Proved")

	for deadline := time.Now().Add(patient); !strings.Contains(again(), "the installed files were changed"); {
		if time.Now().After(deadline) {
			t.Fatal(again())
		}

		time.Sleep(20 * time.Millisecond)
	}
}

func TestTomlABadSumIsNeverAskedFor(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	dir := world.project(t, direct)

	data, err := os.ReadFile(filepath.Clean(filepath.Join(dir, "rtly.lock")))
	if err != nil {
		t.Fatal(err)
	}

	sums := regexp.MustCompile(`sha256 = "[^"]*"`)
	put(t, filepath.Join(dir, "rtly.lock"),
		sums.ReplaceAllString(string(data), `sha256 = "sha256:../../v0/traversed"`))
	world.wrap(func(_ http.ResponseWriter, req *http.Request) bool {
		if strings.Contains(req.URL.String(), "traversed") {
			t.Errorf("asked %s", req.URL)
		}

		return false
	})

	got, _, _ := look(t, world, dir, direct)

	has(t, "hover", got.hover, "could not be compared with rtly.lock")
}

func TestHoverWritesNothingIntoTheProject(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	dir := hub.project(t)

	err := os.Remove(filepath.Join(dir, ".rtly", "checkpoint"))
	if err != nil {
		t.Fatal(err)
	}

	kept := tree(t, dir)
	session := start(t, func(server *lsp.Server) {
		lsp.ServeToml(server, hub.client)
		server.ServeRattle(t.Context(), hub.client)
	})
	session.initialize(map[string]any{})

	uri := session.view(dir)
	wantProof(t, session.read(uri, libUse, "sure(1)"), "proved, says its publisher**")

	if after := tree(t, dir); after != kept {
		t.Errorf("the .rt hover wrote:\n%s\nafter:\n%s", kept, after)
	}

	toml := "dependencies = [\"" + libFull + "@^1.0\"]\n"
	put(t, filepath.Join(dir, manifestFile), toml)

	kept = tree(t, dir)
	deps := uriOf(filepath.Join(dir, manifestFile))
	session.notify("textDocument/didOpen", open(deps, toml))

	where := at(deps, 0, 20)

	for deadline := time.Now().Add(patient); !strings.Contains(ask(t, session, where), "** 1.0.0"); {
		if time.Now().After(deadline) {
			t.Fatal(ask(t, session, where))
		}

		time.Sleep(20 * time.Millisecond)
	}

	if after := tree(t, dir); after != kept {
		t.Errorf("before:\n%s\nafter:\n%s", kept, after)
	}
}

func tree(t *testing.T, dir string) string {
	t.Helper()

	var out []string

	err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		out = append(out, path)

		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	return strings.Join(out, "\n")
}

// ask hovers. A read again publishes its problems, which come between an ask and its answer.
func ask(t *testing.T, session *editor, where map[string]any) string {
	t.Helper()

	id := session.ask(hovered, where)

	for {
		answer := session.next()
		if got, ok := answer["id"].(float64); ok && int(got) == id {
			return text(t, answer["result"])
		}
	}
}

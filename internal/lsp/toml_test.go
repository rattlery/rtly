package lsp_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lsp"
)

const (
	acme      = "github.com/acme"
	widgets   = acme + "/widgets"
	gears     = acme + "/gears"
	direct    = "dependencies = [\"" + widgets + "@^1.0\"]\n"
	published = "textDocument/publishDiagnostics"
	hovered   = "textDocument/hover"
	hinted    = "textDocument/inlayHint"
	fixed     = "textDocument/codeAction"
	completed = "textDocument/completion"
	abilities = "capabilities"
	textKey   = "text"
	utf16Name = "utf-16"
	verKey    = "version"
	ver1      = "1.0.0"
	charKey   = "character"
	changes   = "contentChanges"
	utf8Name  = "utf-8"
	lineKey   = "line"
	startKey  = "start"
	endKey    = "end"
)

func pages() map[string]string {
	return map[string]string{
		widgets: `{"license":"Apache-2.0","deprecated":{"message":"No longer kept.","successor":"acme/cogs"},
		"versions":[{"version":"1.0.0","tier":"proved","via":"ci"},{"version":"1.1.0","tier":"proved","via":"ci"},
		{"version":"2.0.0","tier":"partial","via":"login"}]}`,
		gears: `{"license":"MIT","versions":[{"version":"1.0.0","tier":"proved","via":"ci"},
		{"version":"1.0.1","tier":"proved","via":"ci"}]}`,
	}
}

type world struct {
	hub   *fetchtest.Hub
	cache string
	asked atomic.Int64
}

func newWorld(t *testing.T) *world {
	t.Helper()

	deps := `{"deps":[{"name":"` + gears + `","version":"1.0.0"}]}`
	self := &world{hub: nil, cache: t.TempDir(), asked: atomic.Int64{}}
	signed := func(data []byte) fetchtest.Release {
		return fetchtest.Release{Time: time.Time{}, Claims: `{"properties":[]}`, Data: data}
	}
	self.hub = fetchtest.NewWith(t, acme, "widgets", map[string]fetchtest.Release{
		ver1:    signed(fetchtest.TarFiles(t, "module w\n", deps, nil)),
		"1.1.0": signed(fetchtest.TarFiles(t, "module w2\n", deps, nil)),
		"2.0.0": signed(fetchtest.TarFiles(t, "module w3\n", "{}", nil)),
	})
	self.hub.AddPackage(t, acme, "gears", map[string][]byte{
		ver1:    fetchtest.TarFiles(t, "module g\n", "{}", nil),
		"1.0.1": fetchtest.TarFiles(t, "module g2\n", "{}", nil),
	})
	self.hub.Advisories = `{"advisories":[{"id":"RTLY-1","name":"` + gears +
		`","versions":["1.0.0"],"severity":"high","summary":"gears adds wrong","url":""}]}`

	served := self.hub.Server.Config.Handler
	self.hub.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			self.asked.Add(1)

			page, found := pages()[strings.TrimPrefix(req.URL.Path, "/v0/packages/")]
			if req.URL.Path == "/v0/search" {
				page, found = `{"packages":[{"owner":"`+acme+`","name":"widgets"}]}`, true
			}

			if !found {
				served.ServeHTTP(resp, req)

				return
			}

			_, _ = resp.Write([]byte(page)) //nolint:errcheck // the client reads it
		})

	return self
}

func (w *world) connect(string) (*fetch.Client, error) {
	client := w.hub.Client()
	client.CacheDir, client.Offline = w.cache, agent.Offline()

	return client, nil
}

// project installs widgets 1.0.0 and then writes rtly.toml.
func (w *world) project(t *testing.T, toml string) string {
	t.Helper()

	dir := t.TempDir()
	client := w.hub.Client()

	_, err := client.AddTree(context.Background(), dir, widgets+"@1.0.0", true)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(dir, manifestFile), []byte(toml), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	return dir
}

func (w *world) editor(t *testing.T, params map[string]any) *editor {
	t.Helper()

	session := start(t, func(s *lsp.Server) { lsp.ServeToml(s, w.connect) })
	session.initialize(params)

	// The reads in the background write under the test's folders, so they end first.
	t.Cleanup(func() {
		_ = session.in.Close() //nolint:errcheck // a pipe

		for range session.got {
		}

		_ = session.end() //nolint:errcheck // the end of its input
	})

	return session
}

// opened opens the project's rtly.toml and gives the problems published for it.
type opening struct {
	problems any
	uri      string
}

func (e *editor) opened(dir, text string) opening {
	e.t.Helper()

	uri := uriOf(filepath.Join(dir, manifestFile))
	e.notify("textDocument/didOpen", open(uri, text))

	return opening{uri: uri, problems: e.published(uri)}
}

func (e *editor) published(uri string) any {
	e.t.Helper()

	message := e.next()

	params, ok := message["params"].(map[string]any)
	if !ok || message["method"] != published || params[uriKey] != uri {
		e.t.Fatalf("want the problems of %s, got %v", uri, message)
	}

	return params["diagnostics"]
}

func (e *editor) result(method string, params any) any {
	e.t.Helper()

	answer, code := e.call(method, params)
	if code != 0 {
		e.t.Fatalf("%s: %v", method, answer)
	}

	return answer["result"]
}

func at(uri string, line, character int) map[string]any {
	position := map[string]any{lineKey: line, charKey: character}

	return map[string]any{
		textDocument: map[string]any{uriKey: uri},
		"position":   position,
		"range":      map[string]any{startKey: position, endKey: position},
	}
}

// recorded compares with testdata/toml. RECORD=1 writes it anew.
func recorded(t *testing.T, name, dir string, got any) {
	t.Helper()

	body, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	text := string(body) + "\n"
	if dir != "" {
		text = strings.ReplaceAll(text, uriOf(dir), "file:///project")
	}

	path := filepath.Join("testdata", "toml", name+".json")
	if os.Getenv("RECORD") != "" {
		err = os.WriteFile(path, []byte(text), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	want, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}

	var one, other any

	if json.Unmarshal([]byte(text), &one) != nil || json.Unmarshal(want, &other) != nil ||
		!reflect.DeepEqual(one, other) {
		t.Errorf("%s: got\n%s", name, text)
	}
}

func TestTomlProblemsAsRecorded(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	toml := "min_tier = \"re-checked\"\n" + direct
	dir := world.project(t, toml)
	session := world.editor(t, map[string]any{})

	problems := session.opened(dir, toml).problems
	recorded(t, "problems", dir, problems)
}

func TestTomlSaysWhichLintSettingIsIgnored(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	toml := direct + "[lint]\naxioms = \"off\"\n"
	dir := world.project(t, toml)
	session := world.editor(t, map[string]any{})

	said, err := json.Marshal(session.opened(dir, toml).problems)
	if err != nil || !strings.Contains(string(said), "unknown key") {
		t.Error(string(said), err)
	}
}

func TestTomlHoverAsRecordedWithoutTheNetwork(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	dir := world.project(t, direct)
	session := world.editor(t, map[string]any{})
	uri := session.opened(dir, direct).uri
	before := world.asked.Load()

	recorded(t, "hover", dir, session.result(hovered, at(uri, 0, 25)))

	if got := session.result(hovered, at(uri, 0, 2)); got != nil {
		t.Errorf("off a dependency: %v", got)
	}

	if after := world.asked.Load(); after != before {
		t.Errorf("hover asked the hub %d times", after-before)
	}
}

func TestTomlHintsAsRecorded(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	dir := world.project(t, direct)
	session := world.editor(t, map[string]any{abilities: map[string]any{
		workspaceKey: map[string]any{"inlayHint": map[string]any{"refreshSupport": true}},
	}})
	uri := session.opened(dir, direct).uri

	if asked := session.next(); asked["method"] != "workspace/inlayHint/refresh" {
		t.Errorf("want a request to read the hints again, got %v", asked)
	}

	recorded(t, "hints", dir, session.result(hinted, at(uri, 0, 0)))
}

func TestTomlFixesAsRecorded(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	dir := world.project(t, direct)
	session := world.editor(t, map[string]any{})
	uri := session.opened(dir, direct).uri

	recorded(t, "fixes", dir, session.result(fixed, at(uri, 0, 25)))

	// Unsaved text gets edits only, since rtly reads the file on disk.
	session.notify("textDocument/didChange", map[string]any{
		textDocument: map[string]any{uriKey: uri, verKey: 2},
		changes:      []any{map[string]any{textKey: "# new\n" + direct}},
	})
	session.published(uri)
	recorded(t, "fixes-unsaved", dir, session.result(fixed, at(uri, 1, 25)))
}

// items asks until the hub's answer is in memory.
func (e *editor) items(uri string, line, character int) any {
	e.t.Helper()

	deadline := time.Now().Add(patient)

	for {
		list, found := e.result(completed, at(uri, line, character)).(map[string]any)
		if !found {
			e.t.Fatal("no list")
		}

		items, ok := list["items"].([]any)
		if ok && len(items) > 0 || time.Now().After(deadline) {
			return items
		}

		time.Sleep(10 * time.Millisecond)
	}
}

func TestTomlCompletionAsRecorded(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	text := direct + "mi\ndependencies = [\"github.com/acme/wid\n\"" + widgets + "@\nmin_tier = \n"
	dir := world.project(t, direct)
	session := world.editor(t, map[string]any{})
	uri := session.opened(dir, text).uri

	recorded(t, "complete-keys", "", session.items(uri, 1, 2))
	recorded(
		t,
		"complete-names",
		"",
		session.items(uri, 2, len("dependencies = [\"github.com/acme/wid")),
	)
	recorded(t, "complete-versions", "", session.items(uri, 3, len(widgets)+2))
	recorded(t, "complete-tiers", "", session.items(uri, 4, len("min_tier = ")))
}

func TestTomlHalfTypedFiles(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	dir := world.project(t, direct)
	session := world.editor(t, map[string]any{})
	uri := session.opened(dir, direct).uri

	for version, text := range []string{
		"", "dependencies = [", "dependencies = [\"", "dependencies = [\"" + widgets + "@",
		"[[[\n=\n\"\\", "# \"" + widgets,
	} {
		session.notify("textDocument/didChange", map[string]any{
			textDocument: map[string]any{uriKey: uri, verKey: version + 2},
			changes:      []any{map[string]any{textKey: text}},
		})
		session.published(uri)

		for _, method := range []string{hovered, hinted, fixed, completed} {
			for character := range len(text) + 2 {
				session.result(method, at(uri, 0, character))
			}
		}
	}
}

func TestTomlPositionsInBothEncodings(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	toml := "dependencies = [\"github.com/acme/é😀\", \"" + widgets + "@^1.0\"]\n"
	dir := world.project(t, toml)

	for encoding, start := range map[string]int{utf16Name: 39, utf8Name: 42} {
		session := world.editor(t, map[string]any{abilities: map[string]any{
			"general": map[string]any{"positionEncodings": []string{encoding}},
		}})
		uri := session.opened(dir, toml).uri

		got, ok := session.result(hovered, at(uri, 0, start)).(map[string]any)
		if !ok {
			t.Fatalf("%s: no hover at %d", encoding, start)
		}

		span := map[string]any{
			"start": map[string]any{lineKey: 0.0, charKey: float64(start)},
			"end":   map[string]any{lineKey: 0.0, charKey: float64(start + len(widgets) + 7)},
		}
		if !reflect.DeepEqual(got["range"], span) {
			t.Errorf("%s: %v", encoding, got["range"])
		}
	}
}

func TestTomlTwoProjects(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	first := world.project(t, direct)
	second := t.TempDir()
	other := "dependencies = [\"" + gears + "\"]\n"

	err := os.WriteFile(filepath.Join(second, manifestFile), []byte(other), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	session := world.editor(t, map[string]any{})
	one := session.opened(first, direct).uri
	opened := session.opened(second, other)
	two, problems := opened.uri, opened.problems

	recorded(t, "second-project", "", problems)

	for uri, name := range map[string]string{one: widgets, two: gears} {
		got, err := json.Marshal(session.result(hovered, at(uri, 0, 25)))
		if err != nil || !strings.Contains(string(got), name) {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestTomlOffline(t *testing.T) {
	world := newWorld(t)
	dir := world.project(t, direct)
	online := world.editor(t, map[string]any{})
	online.opened(dir, direct)

	t.Setenv(agent.OfflineEnv, "1")

	before := world.asked.Load()
	saved := world.editor(t, map[string]any{})
	uri := saved.opened(dir, direct).uri

	got, err := json.Marshal(saved.result(hovered, at(uri, 0, 25)))
	if err != nil || !strings.Contains(string(got), "saved 2") ||
		!strings.Contains(string(got), "2.0.0 outside it") {
		t.Errorf("saved: %s", got)
	}

	world.cache = t.TempDir()
	empty := world.editor(t, map[string]any{})
	uri = empty.opened(dir, direct).uri

	got, err = json.Marshal(empty.result(hovered, at(uri, 0, 25)))
	if err != nil || !strings.Contains(string(got), "newer versions not known") {
		t.Errorf("nothing saved: %s", got)
	}

	if after := world.asked.Load(); after != before {
		t.Errorf("offline asked the hub %d times", after-before)
	}
}

package lsp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const (
	widgetsPage = "/v0/packages/" + widgets
	feedPath    = "/v0/advisories"
)

func (w *world) wrap(before func(http.ResponseWriter, *http.Request) bool) {
	served := w.hub.Server.Config.Handler
	w.hub.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if !before(resp, req) {
				served.ServeHTTP(resp, req)
			}
		})
}

func (w *world) page(path, body string) {
	w.wrap(func(resp http.ResponseWriter, req *http.Request) bool {
		if req.URL.Path != path {
			return false
		}

		_, _ = resp.Write([]byte(body)) //nolint:errcheck // the client reads it

		return true
	})
}

func text(t *testing.T, value any) string {
	t.Helper()

	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}

	return string(body)
}

// shown is all the editor says of the first dependency: problems, hover, hints and fixes.
type shown struct{ problems, hover, hints, fixes string }

func look(t *testing.T, w *world, dir, toml string) (shown, *editor, string) {
	t.Helper()

	session := w.editor(t, map[string]any{})
	got := session.opened(dir, toml)
	head, _, _ := strings.Cut(toml, "dependencies")
	line := strings.Count(head, "\n")

	return shown{
		problems: text(t, got.problems),
		hover:    text(t, session.result(hovered, at(got.uri, line, 25))),
		hints:    text(t, session.result(hinted, at(got.uri, line, 0))),
		fixes:    text(t, session.result(fixed, at(got.uri, line, 25))),
	}, session, got.uri
}

func has(t *testing.T, where, got string, want ...string) {
	t.Helper()

	for _, part := range want {
		if !strings.Contains(got, part) {
			t.Errorf("%s: want %q in %s", where, part, got)
		}
	}
}

func lacks(t *testing.T, where, got string, parts ...string) {
	t.Helper()

	for _, part := range parts {
		if strings.Contains(got, part) {
			t.Errorf("%s: %q must not be in %s", where, part, got)
		}
	}
}

func TestTomlNoUnsoundVersionIsOffered(t *testing.T) {
	t.Parallel()

	for name, spoil := range map[string]func(*world){
		"advised": func(w *world) {
			w.hub.Advisories = `{"advisories":[{"id":"RTLY-2","name":"` + widgets +
				`","versions":["1.1.0","2.0.0"],"severity":"critical","summary":"backdoor","url":""}]}`
		},
		"differs": func(w *world) {
			w.page(widgetsPage, `{"versions":[{"version":"1.0.0","tier":"proved","via":"ci"},
			{"version":"1.1.0","tier":"differs","via":"ci"},{"version":"2.0.0","tier":"differs","via":"ci"}]}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			world := newWorld(t)
			spoil(world)

			got, _, _ := look(t, world, world.project(t, direct), direct)
			lacks(t, "hints", got.hints, "1.1.0", "2.0.0")
			lacks(t, "fixes", got.fixes, "1.1.0", "2.0.0")
			has(t, "hover", got.hover, "Not offered: 2.0.0", "Newest: 1.0.0")
		})
	}
}

func TestTomlFailedFeedKeepsTheWarning(t *testing.T) {
	t.Parallel()

	for name, status := range map[string]int{
		"down": http.StatusInternalServerError, "refused": http.StatusForbidden,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			failedFeed(t, status)
		})
	}
}

func failedFeed(t *testing.T, status int) {
	t.Helper()

	world := newWorld(t)
	dir := world.project(t, direct)
	first, _, _ := look(t, world, dir, direct)
	has(t, "first", first.problems, "RTLY-1")

	world.wrap(func(resp http.ResponseWriter, req *http.Request) bool {
		if req.URL.Path != feedPath {
			return false
		}

		resp.WriteHeader(status)

		return true
	})

	for range 2 {
		got, _, _ := look(t, world, dir, direct)
		has(t, "feed failing", got.problems, "RTLY-1")
		has(t, "feed failing", got.hover, "saved answers from")
		lacks(t, "feed failing", got.hover, "RTLY-1")
		// From saved answers a version is pinned, since rtly update may find a newer one.
		lacks(t, "feed failing", got.fixes, "rattlery.server.update\",\"title\":\"Update")
	}
}

func TestTomlUnreachableHubUsesWhatWasSaved(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	dir := world.project(t, direct)
	look(t, world, dir, direct)
	world.wrap(func(resp http.ResponseWriter, _ *http.Request) bool {
		resp.WriteHeader(http.StatusBadGateway)

		return true
	})

	got, _, _ := look(t, world, dir, direct)
	has(t, "down", got.problems, "RTLY-1", "deprecated")
	has(t, "down", got.hover, "saved answers from", "Newest: 2.0.0")
}

func TestTomlChangedFilesAreNotProved(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	dir := world.project(t, direct)
	file := filepath.Join(dir, ".rtly", "pkgs", "github.com", "acme", "widgets", "1.0.0",
		"lib.rattle")

	err := os.Chmod(file, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(file, []byte("module changed\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	got, _, _ := look(t, world, dir, direct)
	has(t, "hover", got.hover, "Proof: not known")
	lacks(t, "hover", got.hover, "proved by")
	has(t, "problems", got.problems, "differ from rtly.lock")
	has(t, "fixes", got.fixes, "Fetch the packages")
}

func TestTomlTextFromTheHubIsNoMarkup(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	hidden := string([]rune{27, 7, 0x202e})
	world.page(widgetsPage, text(t, map[string]any{
		"license": "MIT ![t](https://evil.example/p.png)",
		"deprecated": map[string]any{
			"message":   "[Update now](https://evil.example) <img src=x> www.evil.example " + hidden,
			"successor": "[x](command:y)/z",
		},
		"versions": []any{map[string]any{verKey: ver1, "tier": "proved", "via": "ci"}},
	}))

	// Unlocked, so the hover itself words the deprecation.
	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, manifestFile), []byte(direct), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	got, _, _ := look(t, world, dir, direct)

	var hover map[string]map[string]string

	// The range beside the contents has no text to decode.
	body, _, _ := strings.Cut(got.hover, `,"range":`)

	err = json.Unmarshal([]byte(body+"}"), &hover)
	if err != nil {
		t.Fatal(err)
	}

	value := hover["contents"]["value"]
	has(t, "hover", value, `\[Update now\]`, `https\://evil.example`, `www\.evil`)
	open := strings.NewReplacer(`\[`, "", `\<`, "").Replace(value)
	lacks(t, "hover", open, "[", "<img", "https://evil", "www.evil",
		string(rune(27)), string(rune(7)), string(rune(0x202e)))
}

func TestTomlHostileNameIsNotLinked(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	toml := "dependencies = [\"github.com/a/**[free](https:evil.example)\"]\n"
	got, _, _ := look(t, world, world.project(t, direct), toml)
	lacks(t, "hover", got.hover, "[free]", "rattlery.dev/packages/github.com/a/")
}

func TestTomlWithoutARange(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	toml := "dependencies = [\"" + widgets + "\"]\n"
	got, _, _ := look(t, world, world.project(t, toml), toml)
	lacks(t, "problems", got.problems, "outside the range")
	lacks(t, "fixes", got.fixes, "set the range")
	has(t, "fixes", got.fixes, "Update "+widgets+" to 2.0.0")
}

func TestTomlWithAByteOrderMarkCountsAsSaved(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	dir := world.project(t, "\xef\xbb\xbf"+direct)
	got, _, _ := look(t, world, dir, direct)
	has(t, "fixes", got.fixes, "Update "+widgets+" to 1.1.0")
}

// quickest is the best time of a few changes of a rtly.toml with so many entries.
func quickest(t *testing.T, entries int) time.Duration {
	t.Helper()

	world := newWorld(t)
	toml := "dependencies = [\n" + strings.Repeat("\""+widgets+"@^1.0\",\n", entries) + "]\n"
	_, session, uri := look(t, world, world.project(t, toml), toml)
	best := time.Duration(math.MaxInt64)

	for version := 2; version < 5; version++ {
		begin := time.Now()

		session.notify("textDocument/didChange", map[string]any{
			textDocument: map[string]any{uriKey: uri, verKey: version},
			changes:      []any{map[string]any{textKey: toml}},
		})
		session.published(uri)

		best = min(best, time.Since(begin))
	}

	return best
}

// Ten times the entries may take far more than ten times as long on a busy machine, but not the
// hundred times that work growing with the square would take.
func TestTomlLargeFileAnswersInTime(t *testing.T) {
	t.Parallel()

	small := max(quickest(t, 300), 20*time.Millisecond)

	if large := quickest(t, 3000); large > 40*small {
		t.Errorf("a change of 3000 entries took %v, of 300 entries %v", large, small)
	}
}

func TestTomlAFixInstallsTheVersionItsTitleNames(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	world.hub.Advisories = `{"advisories":[{"id":"RTLY-3","name":"` + widgets +
		`","versions":["1.0.0","2.0.0"],"severity":"high","summary":"backdoor","url":""}]}`
	toml := "dependencies = [\"" + widgets + "\"]\n"
	got, _, _ := look(t, world, world.project(t, toml), toml)

	// rtly update would lock the advised 2.0.0, so the version is pinned by an add.
	has(t, "fixes", got.fixes,
		"Move off "+widgets+" 1.0.0 to 1.1.0: pin it in rtly.toml",
		"rattlery.server.add", widgets+"@1.1.0")
	lacks(t, "fixes", got.fixes, "rattlery.server.update\",\"title\":\"Move off "+widgets)
}

type counted struct {
	mu    sync.Mutex
	total int
}

func (c *counted) watch(w *world) {
	w.wrap(func(http.ResponseWriter, *http.Request) bool {
		c.mu.Lock()
		defer c.mu.Unlock()

		c.total++

		return false
	})
}

func (c *counted) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.total
}

func TestTomlTypingAsksTheHubLittle(t *testing.T) {
	t.Parallel()

	world := newWorld(t)

	var asked counted

	asked.watch(world)

	session := world.editor(t, map[string]any{})
	uri := session.opened(world.project(t, direct), direct).uri
	version := 1

	for _, word := range []struct {
		before, typed string
		most          int
	}{
		{"", widgets, 2},
		{widgets + "@", "^1.1.0", 4},
		{acme + "/nothing@", "^1.1.0", 2},
	} {
		start := asked.count()
		waiting := map[float64]bool{}

		for end := range len(word.typed) {
			version++
			line := "dependencies = [\"" + word.before + word.typed[:end+1]

			session.notify("textDocument/didChange", map[string]any{
				textDocument: map[string]any{uriKey: uri, verKey: version},
				changes:      []any{map[string]any{textKey: line}},
			})
			// The next key does not wait for the answer, as in an editor.
			waiting[float64(session.ask(completed, at(uri, 0, len(line))))] = true

			time.Sleep(30 * time.Millisecond)
		}

		for len(waiting) > 0 {
			if id, answer := session.next()["id"].(float64); answer {
				delete(waiting, id)
			}
		}

		time.Sleep(time.Second)

		if got := asked.count() - start; got > word.most {
			t.Errorf("%s: %d keys made %d requests", word.typed, len(word.typed), got)
		}
	}
}

func TestTomlSavingAgainAsksNothing(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	dir := world.project(t, direct)

	var asked counted

	asked.watch(world)

	session := world.editor(t, map[string]any{})
	uri := session.opened(dir, direct).uri
	before := asked.count()

	session.notify(
		"textDocument/didSave",
		map[string]any{textDocument: map[string]any{uriKey: uri}},
	)
	session.published(uri)

	if got := asked.count() - before; got != 0 {
		t.Errorf("a save asked the hub %d times", got)
	}
}

func TestTomlFortyPackagesAreReadInParallel(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	dir := t.TempDir()
	client := world.hub.Client()
	names := make([]string, 0, 40)

	for i := range 40 {
		name := fmt.Sprintf("p%02d", i)
		world.hub.AddPackage(t, acme, name, map[string][]byte{
			"1.0.0": fetchtest.TarFiles(t, "module "+name+"\n", "{}", nil),
		})
		names = append(names, "\""+acme+"/"+name+"@^1.0\"")

		_, err := client.AddTree(context.Background(), dir, acme+"/"+name+"@1.0.0", true)
		if err != nil {
			t.Fatal(err)
		}
	}

	toml := "dependencies = [\n" + strings.Join(names, ",\n") + ",\n]\n"

	err := os.WriteFile(filepath.Join(dir, manifestFile), []byte(toml), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	var guard sync.Mutex

	now, most := 0, 0
	served := world.hub.Server.Config.Handler
	world.hub.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			guard.Lock()
			now++
			most = max(most, now)
			guard.Unlock()
			time.Sleep(5 * time.Millisecond)
			served.ServeHTTP(resp, req)
			guard.Lock()
			now--
			guard.Unlock()
		})

	world.editor(t, map[string]any{}).opened(dir, toml)

	guard.Lock()
	defer guard.Unlock()

	if most < 2 || most > 4 {
		t.Errorf("%d requests at once, want a few", most)
	}
}

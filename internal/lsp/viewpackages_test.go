package lsp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lsp"
)

const (
	cogs        = acme + "/cogs"
	viewed      = "rattlery/view"
	lensed      = "textDocument/codeLens"
	diagnostics = "diagnostics"
	twoDeps     = "dependencies = [\"" + widgets + "@^1.0\", \"" + cogs + "@^1.0\"]\n"
)

// hostileReadme holds what a stranger might write into a readme.
const hostileReadme = "<script>alert(1)</script> ![pixel](https://example.com/p.png) " +
	"[run](command:rattlery.fetch) <command:x>\n[ref]: https://example.com/"

func standInPage(args []string) {
	var reply any

	switch {
	case args[0] == "info":
		reply = map[string]any{
			"license":      "Apache-2.0",
			"check_proved": 2,
			"check_total":  3,
			"description":  "Turns things [run](command:rattlery.fetch)",
			"versions": []any{
				map[string]any{verKey: ver1},
				map[string]any{verKey: "2.0.0-rc.1"},
			},
		}
	case slices.Contains(args, "--readme"):
		reply = map[string]any{"readme": hostileReadme}
	default:
		reply = map[string]any{"items": []any{map[string]any{
			"name": "w::turn", "status": "proved", "signature": "pub fn turn(n: u32) -> u32",
			"ensures": []any{"result > n"}, "doc": "![doc](https://example.com/d.png)",
		}}}
	}

	_ = json.NewEncoder(os.Stdout).Encode(reply) //nolint:errcheck,errchkjson // the parent reads it
}

// doubled is a project with two dependencies that ask for gears at two versions, where widgets
// is yanked and the re-check of gears failed.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func doubled(t *testing.T) (*world, string) {
	t.Helper()

	world := newWorld(t)
	world.hub.AddPackage(
		t,
		acme,
		"cogs",
		map[string][]byte{ver1: fetchtest.TarFiles(t, "module c\n",
			`{"deps":[{"name":"`+gears+`","version":"1.0.1"}]}`, nil)},
	)

	served := world.hub.Server.Config.Handler
	said := map[string]string{
		widgets: `{"license":"Apache-2.0","versions":[{"version":"1.0.0","tier":"proved","via":"ci","yanked":true}]}`,
		gears: `{"license":"MIT","versions":[{"version":"1.0.1","tier":"proved","via":"ci",
		"recheck":{"status":"rechecked","differs":1}}]}`,
		cogs: `{"license":"MIT","versions":[{"version":"1.0.0","tier":"proved","via":"ci"}]}`,
	}
	world.hub.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			page, found := said[strings.TrimPrefix(req.URL.Path, "/v0/packages/")]
			if !found {
				served.ServeHTTP(resp, req)

				return
			}

			_, _ = fmt.Fprint(resp, page) //nolint:errcheck // the client reads it
		})

	dir := t.TempDir()
	client := world.hub.Client()

	for _, spec := range []string{widgets + "@1.0.0", cogs + "@1.0.0"} {
		_, err := client.AddTree(context.Background(), dir, spec, true)
		if err != nil {
			t.Fatal(err)
		}
	}

	put(t, filepath.Join(dir, "rtly.toml"), twoDeps)

	return world, dir
}

// as is the value as T, or the zero value where it is something else.
//
//nolint:ireturn // the type is the caller's
func as[T any](value any) T {
	out, _ := value.(T) //nolint:errcheck,revive // the zero value fails the checks that follow

	return out
}

func view(session *editor, uri, node string) map[string]any {
	session.t.Helper()

	id := "packages"
	if strings.Contains(node, "@") {
		id = "page"
	}

	got, ok := session.result(viewed, map[string]any{"id": id, uriKey: uri, "node": node}).(map[string]any)
	if !ok {
		session.t.Fatal("no page")
	}

	return got
}

func recordedPage(t *testing.T, name, dir string, got map[string]any) {
	t.Helper()

	if got["asOf"] != nil {
		got["asOf"] = "dated"
	}

	body, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}

	text := strings.ReplaceAll(string(body)+"\n", uriOf(dir), "file:///project")
	path := filepath.Join("testdata", "packages", name+".json")

	if os.Getenv("RECORD") != "" {
		put(t, path, text)
	}

	want, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}

	if strings.ReplaceAll(string(want), "\r\n", "\n") != text {
		t.Errorf("%s: got\n%s", name, text)
	}
}

func TestPackageViewsAsRecordedOnlineAndOffline(t *testing.T) {
	t.Setenv(agent.OfflineEnv, "")

	world, dir := doubled(t)
	session := world.viewing(t, map[string]any{})
	uri := session.opened(dir, twoDeps).uri

	recordedPage(t, "tree", dir, view(session, uri, ""))
	recordedPage(t, "report", dir, view(session, uri, "report"))
	recordedPage(t, "why", dir, view(session, uri, widgets))

	t.Setenv(agent.OfflineEnv, "1")

	later := world.viewing(t, map[string]any{})
	later.opened(dir, twoDeps)
	recordedPage(t, "offline", dir, view(later, uri, ""))

	world.cache = t.TempDir()
	empty := world.viewing(t, map[string]any{})
	empty.opened(dir, twoDeps)

	if note := view(empty, uri, "")["markdown"]; !strings.Contains(fmt.Sprint(note), "Missing") {
		t.Errorf("nothing saved, yet: %v", note)
	}
}

func TestSortTheDependencies(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	dir := world.project(t, twoDeps)
	session := world.viewing(t, map[string]any{})
	uri := session.opened(dir, twoDeps).uri

	got := fmt.Sprint(session.result(fixed, at(uri, 0, 0)))
	if !strings.Contains(got, "Sort the dependencies") {
		t.Errorf("got %s", got)
	}
}

func TestUpdateLensCountsOnceOpened(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	release := func(source string) []byte {
		return fetchtest.TarFiles(
			t,
			source,
			"{}",
			map[string]string{"src/lib.rt": "pub fn turn() {}\n"},
		)
	}
	world.hub.AddPackage(t, acme, "cogs", map[string][]byte{
		ver1: release("module c\n"), "1.1.0": release("module c2\n"),
	})

	served := world.hub.Server.Config.Handler
	world.hub.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v0/packages/"+cogs {
				served.ServeHTTP(resp, req)

				return
			}

			_, _ = fmt.Fprint( //nolint:errcheck // the client reads it
				resp,
				`{"versions":[{"version":"1.0.0"},{"version":"1.1.0"}]}`,
			)
		})

	toml := "dependencies = [\"" + cogs + "@^1.0\"]\n"
	dir := t.TempDir()

	_, err := world.hub.Client().AddTree(context.Background(), dir, cogs+"@1.0.0", true)
	if err != nil {
		t.Fatal(err)
	}

	put(t, filepath.Join(dir, "rtly.toml"), toml)

	session := world.viewing(t, map[string]any{initOptions: map[string]any{saidTrusted: true}})
	uri := session.opened(dir, toml).uri

	title := func() string { return fmt.Sprint(session.result(lensed, at(uri, 0, 0))) }
	if got := title(); !strings.Contains(got, "Update to 1.1.0: see what changes") {
		t.Fatalf("got %s", got)
	}

	view(session, uri, "update:"+cogs+"@1.1.0")

	if got := title(); !strings.Contains(got, "Update to 1.1.0: no call loses a promise") {
		t.Errorf("got %s", got)
	}
}

func TestPackagePageShowsNothingActive(t *testing.T) {
	t.Setenv(fakeEnv, "page")

	world := newWorld(t)
	dir := world.project(t, direct)
	session := world.viewing(t, map[string]any{initOptions: map[string]any{saidTrusted: true}})
	uri := session.opened(dir, direct).uri

	page := view(session, uri, widgets+"@1.0.0")
	text := fmt.Sprint(page["markdown"])
	web := "[Open on rattlery.dev](https://rattlery.dev/packages/" + widgets + ")"

	about := `Turns things \[run\](command:rattlery.fetch)`

	if !strings.Contains(text, web) || !strings.Contains(text, about) {
		t.Errorf("no escaped description or no web link in\n%s", text)
	}

	text = strings.NewReplacer(web, "", about, "").Replace(text)

	for _, active := range []string{"<script", "](", "<command:", "]: "} {
		if strings.Contains(text, active) {
			t.Errorf("%q is left in\n%s", active, text)
		}
	}

	for _, said := range []string{
		"The hub states that its checker proved 2 of 3", "ensures result > n", "Log entry: ",
		"log holds this archive", "they match the logged archive",
	} {
		if !strings.Contains(text, said) {
			t.Errorf("%q is missing from\n%s", said, text)
		}
	}

	if nodes := fmt.Sprint(page["nodes"]); strings.Contains(nodes, "rc.1") {
		t.Errorf("a pre-release is offered: %s", nodes)
	}

	other := view(session, uri, widgets+"@--help")
	if got := fmt.Sprint(other["markdown"]); !strings.Contains(got, "No package was asked for") {
		t.Errorf("got %s", got)
	}
}

func disputing(t *testing.T, world *world, reason, differs string) string {
	t.Helper()

	dir := world.project(t, direct)
	world.hub.Advisories = `{"advisories":[{"id":"RTLY-2","name":"` + widgets +
		`","versions":["1.0.0"],"severity":"low","summary":"turns [twice](command:x)","url":""}]}`

	said, err := json.Marshal(reason)
	if err != nil {
		t.Fatal(err)
	}

	page := `{"license":"Apache-2.0","versions":[{"version":"1.0.0","tier":"proved","via":"ci",` +
		`"recheck":{"status":"rechecked","proved":2,"total":2,"differs":` + differs + `},"disputed":` +
		string(said) + `}]}`
	served := world.hub.Server.Config.Handler
	world.hub.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v0/packages/"+widgets {
				served.ServeHTTP(resp, req)

				return
			}

			_, _ = fmt.Fprint(resp, page) //nolint:errcheck // the client reads it
		})

	return dir
}

func TestADisputeIsSaidOnThePageAndTheTree(t *testing.T) {
	t.Setenv(fakeEnv, "page")

	long := strings.Repeat("a", 300)

	for _, one := range []struct{ reason, said string }{
		{"decode accepts an odd length.", ":** decode accepts an odd length."},
		{"wrong\n\n# **[run](command:x)**", ":** wrong \\# `**[run](command:x)**`"},
		{string(rune(0x200b)), "**"},
		{long, ":** " + long[:200] + "..."},
	} {
		world := newWorld(t)
		dir := disputing(t, world, one.reason, "0")
		session := world.viewing(t, map[string]any{initOptions: map[string]any{saidTrusted: true}})
		uri := session.opened(dir, direct).uri

		page := view(session, uri, widgets+"@1.0.0")
		text := as[string](page["markdown"])

		for _, want := range []string{
			"Licence: Apache-2.0\n\n⚠ **1.0.0 is disputed" + one.said,
			"**This version has an advisory RTLY-2 (low): turns `[twice](command:x`)**",
			"Proof: proved by publisher, not re-checked",
			"### w::turn (disputed)",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("%q is missing from\n%s", want, text)
			}
		}

		if strings.Contains(text, "(proved)") || strings.Contains(text, "checker proved") {
			t.Errorf("called proved:\n%s", text)
		}

		if nodes := fmt.Sprint(page["nodes"]); !strings.Contains(nodes, "disputed, advisory") {
			t.Errorf("no mark on the version: %s", nodes)
		}

		tree := fmt.Sprint(view(session, uri, ""))
		if !strings.Contains(tree, "Proof: proved by publisher, not re-checked") ||
			strings.Contains(tree, "pass-filled") {
			t.Errorf("the tree: %s", tree)
		}
	}
}

func TestADisputeKeepsAFailedReCheck(t *testing.T) {
	t.Setenv(fakeEnv, "page")

	world := newWorld(t)
	dir := disputing(t, world, "wrong", "1")
	session := world.viewing(t, map[string]any{initOptions: map[string]any{saidTrusted: true}})
	uri := session.opened(dir, direct).uri

	text := as[string](view(session, uri, widgets+"@1.0.0")["markdown"])
	if !strings.Contains(text, "Proof: re-check failed") {
		t.Errorf("got %s", text)
	}
}

// viewing is world.editor with the views and lenses served too.
func (w *world) viewing(t *testing.T, params map[string]any) *editor {
	t.Helper()

	session := start(t, func(s *lsp.Server) {
		lsp.Commands(s)
		lsp.ServeToml(s, w.connect)
		s.ServeFeatures()
	})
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

// released adds a package cogs with these sources of its library, as 1.0.0 and the next version.
func released(t *testing.T, world *world, next, first, second string) {
	t.Helper()

	release := func(module, source string) []byte {
		return fetchtest.TarFiles(t, module, "{}", map[string]string{"src/lib.rt": source})
	}
	world.hub.AddPackage(t, acme, "cogs", map[string][]byte{
		ver1: release("module c\n", first), next: release("module c2\n", second),
	})

	served := world.hub.Server.Config.Handler
	world.hub.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v0/packages/"+cogs {
				served.ServeHTTP(resp, req)

				return
			}

			_, _ = fmt.Fprintf( //nolint:errcheck // the client reads it
				resp,
				`{"versions":[{"version":"1.0.0"},{"version":%q}]}`,
				next,
			)
		})
}

func locking(t *testing.T, world *world, toml string) string {
	t.Helper()

	dir := t.TempDir()

	_, err := world.hub.Client().AddTree(context.Background(), dir, cogs+"@1.0.0", true)
	if err != nil {
		t.Fatal(err)
	}

	put(t, filepath.Join(dir, "rtly.toml"), toml)

	return dir
}

const (
	low  = "    ensures low { result <= x }\n"
	high = "    ensures high { result >= 0 }\n"
)

func absolute(clauses string) string { return "pub fn abs(x: i64) -> i64\n" + clauses + "{ x }\n" }

func TestAnUpdateThatLosesAPromise(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	released(t, world, "1.1.0", absolute(low+high), absolute(high))

	toml := "dependencies = [\"" + cogs + "@^1.0\"]\n"
	dir := locking(t, world, toml)
	put(t, filepath.Join(dir, "main.rt"),
		"use rtly_acme_cogs::abs;\npub fn main() { abs(1); }\n")

	session := world.viewing(t, map[string]any{initOptions: map[string]any{saidTrusted: true}})
	uri := session.opened(dir, toml).uri

	got := fmt.Sprint(view(session, uri, "update:"+cogs+"@1.1.0"))
	for _, said := range []string{"1 call loses a promise", "loses abs.low", "main.rt"} {
		if !strings.Contains(got, said) {
			t.Errorf("%q is missing from %s", said, got)
		}
	}

	lenses := fmt.Sprint(session.result(lensed, at(uri, 0, 0)))
	if !strings.Contains(lenses, "Update to 1.1.0: 1 call loses a promise") {
		t.Errorf("got %s", lenses)
	}
}

func TestNoRangeNeverCrossesAMajorVersion(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	released(t, world, "2.0.0", "", "")

	toml := "dependencies = [\"" + cogs + "\"]\n"
	dir := locking(t, world, toml)
	session := world.viewing(t, map[string]any{})
	uri := session.opened(dir, toml).uri

	got := fmt.Sprint(view(session, uri, ""))
	if strings.Contains(got, "within their ranges") ||
		!strings.Contains(got, "may break your code") {
		t.Errorf("got %s", got)
	}
}

func TestLicencesAndTheMenuRuns(t *testing.T) {
	t.Setenv(fakeEnv, "say")

	world := newWorld(t)
	dir := world.project(t, direct)
	session := world.viewing(t, map[string]any{})
	uri := session.opened(dir, direct).uri

	licences := fmt.Sprint(view(session, uri, "licences")["nodes"])
	for _, said := range []string{"label:Apache-2.0", "label:MIT", "label:" + gears} {
		if !strings.Contains(licences, said) {
			t.Errorf("%q is missing from %s", said, licences)
		}
	}

	ran := map[string]string{}
	nodes := as[[]any](view(session, uri, "")["nodes"])

	for _, node := range nodes {
		fields := as[map[string]any](node)
		acts := as[[]any](fields["acts"])

		for _, one := range acts {
			act := as[map[string]any](one)
			name := as[string](act[commandField])
			args, isMap := act["args"].(map[string]any)

			if isMap && (name == lsp.CommandRemove || name == lsp.CommandFetch ||
				name == lsp.CommandVerify) {
				reply := as[map[string]any](session.result(executeCommand, command(name, args)))
				ran[name] = fmt.Sprint(reply["args"])
			}
		}
	}

	want := map[string]string{
		lsp.CommandRemove: "[remove --json " + widgets + "]",
		lsp.CommandFetch:  "[fetch --json]",
		lsp.CommandVerify: "[verify --json]",
	}
	if !maps.Equal(ran, want) {
		t.Errorf("ran %v", ran)
	}
}

// marked reads messages until a file has a warning, and gives its warnings.
func (e *editor) marked(uri string) string {
	e.t.Helper()

	for {
		message := e.next()

		params, ok := message["params"].(map[string]any)
		if !ok || message["method"] != published || params[uriKey] != uri {
			continue
		}

		if found, ok := params[diagnostics].([]any); ok && len(found) > 0 {
			return fmt.Sprint(found)
		}
	}
}

func TestCallsIntoAYankedReleaseAreMarked(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	served := hub.hub.Server.Config.Handler
	hub.hub.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v0/packages/"+libFull {
				served.ServeHTTP(resp, req)

				return
			}

			_, _ = fmt.Fprint( //nolint:errcheck // the client reads it
				resp,
				`{"versions":[{"version":"1.0.0","yanked":true}]}`,
			)
		})

	dir := hub.project(t)
	session := start(t, func(s *lsp.Server) { lsp.ServeToml(s, hub.client) })
	session.initialize(map[string]any{})

	uri := uriOf(filepath.Join(dir, "main.rt"))
	session.notify("textDocument/didOpen", open(uri, libUse))

	if got := session.marked(uri); !strings.Contains(got, libFull+" 1.0.0 is yanked") {
		t.Errorf("got %s", got)
	}
}

func TestAPartialReCheckIsMarkedAsPartial(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	served := hub.hub.Server.Config.Handler
	hub.hub.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v0/packages/"+libFull {
				served.ServeHTTP(resp, req)

				return
			}

			_, _ = fmt.Fprint( //nolint:errcheck // the client reads it
				resp,
				`{"versions":[{"version":"1.0.0","tier":"partial",`+
					`"recheck":{"status":"rechecked","proved":1,"total":2}}]}`,
			)
		})

	dir := hub.project(t)
	session := start(t, func(s *lsp.Server) { lsp.ServeToml(s, hub.client) })
	session.initialize(map[string]any{})

	uri := uriOf(filepath.Join(dir, "main.rt"))
	session.notify("textDocument/didOpen", open(uri, libUse))

	got := session.marked(uri)
	if !strings.Contains(got, "proved 1 of 2 claimed properties") ||
		!strings.Contains(got, "severity:3") {
		t.Errorf("got %s", got)
	}
}

func TestAnEditedPackageFileIsNoLongerCovered(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	dir := hub.project(t)

	found, err := filepath.Glob(filepath.Join(dir, ".rtly", "pkgs", "*", "*", "*", "*", libFile))
	if err != nil || len(found) == 0 {
		t.Fatal("no installed source", err)
	}

	put(t, found[0], "changed\n")

	session := start(t, func(s *lsp.Server) { lsp.ServeToml(s, hub.client) })
	session.initialize(map[string]any{})

	uri := uriOf(found[0])
	session.notify("textDocument/didOpen", open(uri, "changed\n"))

	if got := session.marked(uri); !strings.Contains(got, "no longer covers it") {
		t.Errorf("got %s", got)
	}
}

package lsp_test

import (
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/lsp"
)

const (
	rehint      = "workspace/inlayHint/refresh"
	recolour    = "workspace/semanticTokens/refresh"
	viewChanged = "rattlery/viewChanged"
	rangeKey    = "range"
	nodeKey     = "node"
	pageView    = "page"
	supportKey  = "refreshSupport"
	hexName     = "github.com/rattlery/hex"
)

func refreshing(dir string) map[string]any {
	supported := map[string]any{supportKey: true}

	return map[string]any{
		rootKey: uriOf(dir), initOptions: map[string]any{saidTrusted: true},
		abilities: map[string]any{workspaceKey: map[string]any{
			"inlayHint": supported, "semanticTokens": supported,
		}},
	}
}

// askedAgain waits for each of the requests, in any order.
func (e *editor) askedAgain(methods ...string) {
	e.t.Helper()

	wanted := map[any]bool{}
	for _, method := range methods {
		wanted[method] = true
	}

	for len(wanted) > 0 {
		delete(wanted, e.next()[methodField])
	}
}

func (e *editor) redrawn(view string) {
	e.t.Helper()

	for !strings.Contains(e.until(viewChanged), `"id":"`+view+`"`) {
		continue
	}
}

func TestHintsAndColoursAreAskedForAgainOnceTheProjectIsReadAndNamed(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	locked := ".rtly/pkgs/github.com/rattlery/hex/" + libVersion
	writeTree(t, dir, map[string]string{
		manifestFile:           "[package]\nname = \"github.com/rattlery/shapes\"\n",
		libName:                crateUser,
		"specs/one.antt":       "len : ℕ\n",
		locked + "/src/lib.rt": "pub fn encode() {}\n",
		lock.FileName: string(lock.File{Packages: []lock.Package{{
			Name: hexName, Version: libVersion, SHA256: strings.Repeat("0", 64),
			Publisher: "", Signed: "", Module: "", Index: 0, Direct: true,
		}}}.Encode()),
	})
	library(t, filepath.Join(dir, filepath.FromSlash(locked), "BUILD.bazel"), "other")

	session := start(t, (*lsp.Server).ServeFeatures)
	session.initialize(refreshing(dir))

	// An .antt file reads the project, and only the first .rt file has it read for crate names.
	for _, name := range []string{"specs/one.antt", libName} {
		uri := uriOf(filepath.Join(dir, filepath.FromSlash(name)))
		session.notify("textDocument/didOpen", open(uri, crateUser))
		session.askedAgain(rehint, recolour)
	}
}

func whole(uri string) map[string]any {
	return map[string]any{
		textDocument: map[string]any{uriKey: uri},
		rangeKey: map[string]any{
			startKey: map[string]any{lineKey: 0, charKey: 0},
			endKey:   map[string]any{lineKey: 9, charKey: 0},
		},
	}
}

// rattleEditor opens a file that calls a package, whose proofs the hub holds back until release.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func rattleEditor(t *testing.T) (*editor, string, func()) {
	t.Helper()

	hub := newRtHub(t, "")
	// The crate name in the build file is how the text beside a call knows the package.
	hub.hub = fetchtest.NewImported(t, "acme", "lib", map[string]fetchtest.Release{libVersion: {
		Time: time.Time{}, Claims: libClaims,
		Data: fetchtest.TarFiles(t, "module a\n", "{}", map[string]string{
			libFile: libSource, "BUILD.bazel": "rattle_library(name = \"acme__lib\")\n",
		}),
	}}, "", "")
	dir := hub.project(t)
	held := make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	served := hub.hub.Server.Config.Handler
	hub.hub.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			<-held
			served.ServeHTTP(resp, req)
		},
	)

	t.Cleanup(release)

	session := start(t, func(server *lsp.Server) {
		server.ServeFeatures()
		server.ServeRattle(t.Context(), hub.client)
	})
	session.initialize(refreshing(dir))
	uri := session.view(dir)
	session.askedAgain(rehint, recolour, rehint, recolour)

	return session, uri, release
}

func TestHintsAreAskedForAgainOnceAProofIsReadAndNotAfterThat(t *testing.T) {
	t.Parallel()

	session, uri, release := rattleEditor(t)
	if got := session.answer(hinted, whole(uri)); strings.Contains(got, "proved") {
		t.Fatal("the proof was not held back:", got)
	}

	release()
	session.until(rehint)

	if got := session.answer(hinted, whole(uri)); !strings.Contains(got, "proved") {
		t.Error(got)
	}

	for range 2 {
		time.Sleep(time.Second)

		asked := session.ask(hinted, whole(uri))

		for {
			got := session.next()
			if got[methodField] == rehint {
				t.Fatal("asked again though nothing changed")
			}

			if got[methodField] == nil && got["id"] == float64(asked) {
				break
			}
		}
	}
}

func TestContractsViewIsRedrawnOnceAProofIsRead(t *testing.T) {
	t.Parallel()

	session, uri, release := rattleEditor(t)

	got := session.answer(viewMethod, map[string]any{
		"id": contractsView, uriKey: uri,
		nodeKey: "fn:main.rt:" + strconv.Itoa(strings.Index(libUse, "main")),
	})
	if strings.Contains(got, "not proved") {
		t.Fatal("the proof was not held back:", got)
	}

	release()
	session.redrawn("contracts")
}

func TestAPageThatWasStillReadingIsRedrawn(t *testing.T) {
	t.Parallel()

	world := newWorld(t)
	dir := world.project(t, direct)
	session := world.viewing(t, map[string]any{})
	session.opened(dir, direct)

	// A second folder has not been read, whatever the first one has.
	other := world.project(t, direct)
	uri := uriOf(filepath.Join(other, "rtly.toml"))

	got := session.answer(viewMethod, map[string]any{
		"id": pageView, uriKey: uri, nodeKey: hexName + "@1.0.0",
	})
	if !strings.Contains(got, "Reading the project...") {
		t.Fatal(got)
	}

	session.redrawn(pageView)
}

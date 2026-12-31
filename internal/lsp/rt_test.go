package lsp_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/logcheck"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lsp"
	"github.com/rattlery/rtly/internal/root"
)

const (
	libFull    = "github.com/acme/lib"
	libVersion = "1.0.0"
	libSource  = "pub fn sure(n: u32) -> u32\n    requires { n < 10 }\n    ensures { result == n }\n{\n    n\n}\n" +
		"pub fn open() ensures { ⊤ } {}\npub fn bare() {}\n" +
		"mod a {\n    pub fn twice() ensures { ⊤ } {}\n}\nmod b {\n    pub fn twice() ensures { ⊤ } {}\n}\n"
	libClaims = `{"properties":[{"name":"sure","status":"proved","covers":"acme__lib::sure"},` +
		`{"name":"open","status":"assumed","covers":"acme__lib::open"},` +
		`{"name":"twice","status":"proved","covers":"acme__lib::twice"}]}`
	libUse = "use acme__lib::{a, bare, open, sure};\n" +
		"fn main() {\n    sure(1);\n    open();\n    bare();\n    a::twice();\n}\n"
)

type rtHub struct {
	hub  *fetchtest.Hub
	http *http.Client
	// state and cache are folders of the client, none when empty.
	state, cache string
	keys         []hybrid.PublicKey
	requests     atomic.Int64
	offline      atomic.Bool
}

type roundTrip func(*http.Request) (*http.Response, error)

func (r roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return r(req) }

func newRtHub(t *testing.T, kind string) *rtHub {
	t.Helper()

	out := &rtHub{
		hub: fetchtest.NewImported(t, "acme", "lib", map[string]fetchtest.Release{libVersion: {
			Time: time.Time{}, Claims: libClaims,
			Data: fetchtest.TarFiles(t, "module a\n", "{}", map[string]string{libFile: libSource}),
		}}, kind, ""),
		http: nil, keys: nil, state: "", cache: "",
		requests: atomic.Int64{}, offline: atomic.Bool{},
	}
	out.serve(nil)

	return out
}

func (h *rtHub) serve(rootFile []byte) {
	h.http = &http.Client{
		Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			h.requests.Add(1)

			if rootFile == nil || req.URL.Path != "/root.json" {
				got, err := http.DefaultTransport.RoundTrip(req)
				// The real hosts name their answers, which is what lets a client save them.
				if err == nil && got.StatusCode == http.StatusOK && got.Header.Get("ETag") == "" {
					got.Header.Set("ETag", `"same"`)
				}

				return got, err //nolint:wrapcheck // the transport's own error
			}

			answer := httptest.NewRecorder()
			_, _ = answer.Write(rootFile) //nolint:errcheck // a buffer

			return answer.Result(), nil
		}),
		CheckRedirect: nil, Jar: nil, Timeout: 0,
	}
}

func (h *rtHub) client(string) (*fetch.Client, error) {
	out := h.hub.Client()
	out.HTTP, out.RootKeys, out.StateDir, out.CacheDir = h.http, h.keys, h.state, h.cache
	out.Offline = h.offline.Load()

	return out, nil
}

// project is a folder that depends on the hub's package and calls it.
func (h *rtHub) project(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	client := h.hub.Client()

	_, err := client.Add(context.Background(), dir, libFull)
	if err != nil {
		t.Fatal(err)
	}

	put(t, filepath.Join(dir, "main.rt"), libUse)

	return dir
}

func put(t *testing.T, path, text string) {
	t.Helper()

	err := os.WriteFile(path, []byte(text), 0o600) //nolint:gosec // a test's own path
	if err != nil {
		t.Fatal(err)
	}
}

func rtEditor(t *testing.T, hub *rtHub) *editor {
	t.Helper()

	session := start(t, func(server *lsp.Server) { server.ServeRattle(t.Context(), hub.client) })
	got := session.initialize(map[string]any{})

	capabilities, ok := got[abilities].(map[string]any)
	if offered := capabilities["hoverProvider"]; !ok || offered == nil {
		t.Fatal(got)
	}

	return session
}

// view opens main.rt of a project with the text.
func (e *editor) view(dir string) string {
	e.t.Helper()

	uri := uriOf(filepath.Join(dir, "main.rt"))
	e.notify("textDocument/didOpen", open(uri, libUse))

	return uri
}

// at gives the hover on the first character of the word in text, "" where there is none.
func (e *editor) at(uri, text, word string) string {
	e.t.Helper()

	before, _, found := strings.Cut(text, word)
	if !found {
		e.t.Fatalf("no %q in %q", word, text)
	}

	line := strings.Count(before, "\n")
	column := len(utf16.Encode([]rune(before[strings.LastIndexByte(before, '\n')+1:])))

	answer, code := e.call("textDocument/hover", map[string]any{
		textDocument: map[string]any{uriKey: uri},
		"position":   map[string]any{"line": line, "character": column},
	})
	if code != 0 {
		e.t.Fatal(answer)
	}

	result, shown := answer["result"].(map[string]any)
	if !shown {
		return ""
	}

	contents, shown := result["contents"].(map[string]any)
	if !shown {
		e.t.Fatal(answer)
	}

	value, ok := contents["value"].(string)
	if !ok {
		e.t.Fatal(answer)
	}

	return value
}

// read hovers until the proof state has been read.
func (e *editor) read(uri, text, word string) string {
	e.t.Helper()

	for deadline := time.Now().Add(patient); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		got := e.at(uri, text, word)
		if !strings.Contains(got, "Reading the proof") {
			return got
		}
	}

	e.t.Fatal("the proof state was never read")

	return ""
}

func proofLineOf(t *testing.T, hover string) string {
	t.Helper()

	_, after, found := strings.Cut(hover, "\n---\n\n")
	if !found {
		t.Fatalf("no proof line in %q", hover)
	}

	return after
}

func wantProof(t *testing.T, hover string, parts ...string) {
	t.Helper()

	line := proofLineOf(t, hover)
	for _, part := range parts {
		if !strings.Contains(line, part) {
			t.Errorf("want %q in %q", part, line)
		}
	}
}

func neverProved(t *testing.T, hover string) {
	t.Helper()

	line := proofLineOf(t, hover)
	if !strings.Contains(line, "**Proof not known**") &&
		!strings.Contains(line, "**Reading the proof**") {
		t.Errorf("want nothing known in %q", line)
	}

	if strings.Contains(line, "Proved") || strings.Contains(line, "proved, says") {
		t.Error(hover)
	}
}

func TestHoverOnACallIntoALockedPackage(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	dir := hub.project(t)
	session := rtEditor(t, hub)
	uri := session.view(dir)

	got := session.read(uri, libUse, "sure(1)")
	for _, part := range []string{
		"\n\n`github.com/acme/lib`", "```rattle\npub fn sure(n: u32) -> u32\n",
		"    requires { n < 10 }\n    ensures { result == n }\n```",
	} {
		if !strings.Contains(got, strings.ReplaceAll(part, "\\_", "_")) &&
			!strings.Contains(got, part) {
			t.Errorf("want %q in %q", part, got)
		}
	}

	wantProof(t, got, "**1.0.0 proved, says its publisher**", "no re-check by Rattlery confirms it")
	wantProof(t, session.read(uri, libUse, "open();"), "**Not proved in 1.0.0**")
	wantProof(t, session.read(uri, libUse, "bare();"), "**No contract**")

	twice := session.read(uri, libUse, "twice()")
	neverProved(t, twice)

	for _, word := range []string{"main", "fn", "use"} {
		if got := session.at(uri, libUse, word); got != "" {
			t.Errorf("on %s: %q", word, got)
		}
	}

	// Once read, a hover asks the hub nothing.
	before := hub.requests.Load()

	for range 20 {
		wantProof(t, session.at(uri, libUse, "sure(1)"), "proved, says its publisher**")
	}

	if after := hub.requests.Load(); before == 0 || after != before {
		t.Errorf("requests: %d, then %d", before, after)
	}
}

func TestTheFirstHoverCarriesTheProofState(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	dir := hub.project(t)
	session := rtEditor(t, hub)
	uri := session.view(dir)

	wantProof(t, session.at(uri, libUse, "sure(1)"), "proved, says its publisher**")
}

func TestHoverOnUnsavedTextCountsInUTF16(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	dir := hub.project(t)
	session := rtEditor(t, hub)
	uri := session.view(dir)
	session.read(uri, libUse, "sure(1)")

	text := strings.Replace(libUse, "    sure(1);", "    let s = \"😀é\"; sure(2); open(", 1)
	session.notify("textDocument/didChange", map[string]any{
		textDocument: map[string]any{uriKey: uri, verKey: 2},
		changes:      []any{map[string]any{textKey: text}},
	})
	wantProof(t, session.read(uri, text, "sure(2)"), "proved, says its publisher**")
}

func TestHoverSaysImportAndCarriesADispute(t *testing.T) {
	t.Parallel()

	imported := newRtHub(t, "import")
	session := rtEditor(t, imported)
	uri := session.view(imported.project(t))
	wantProof(t, session.read(uri, libUse, "sure(1)"), "proved at import**", "no re-check")

	disputed := newRtHub(t, "")
	dir := disputed.project(t)
	disputed.hub.Package = `{"versions":[{"version":"1.0.0","disputed":"wrong\n**claim**"}]}`
	session = rtEditor(t, disputed)
	uri = session.view(dir)
	hover := session.read(uri, libUse, "sure(1)")
	wantProof(t, hover, "is disputed:** wrong \\*\\*claim\\*\\*")

	if says(hover) {
		t.Error(hover)
	}
}

func TestHoverNotKnownForAChangedFileInOneOfTwoProjects(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	one, two := hub.project(t), hub.project(t)
	session := rtEditor(t, hub)
	first, second := session.view(one), session.view(two)
	wantProof(t, session.read(first, libUse, "sure(1)"), "proved, says its publisher**")
	wantProof(t, session.read(second, libUse, "sure(1)"), "proved, says its publisher**")

	put(t, filepath.Join(graph.Folder(two, libFull, libVersion), libFile), libSource+"\n")

	// The very next hover may not repeat what was read before the change.
	neverProved(t, session.at(second, libUse, "sure(1)"))
	neverProved(t, session.read(second, libUse, "sure(1)"))
	wantProof(t, session.read(first, libUse, "sure(1)"), "proved, says its publisher**")
}

func TestHoverReadsAgainWhenTheModuleFileChanges(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	dir := hub.project(t)
	session := rtEditor(t, hub)
	uri := session.view(dir)
	wantProof(t, session.read(uri, libUse, "sure(1)"), "proved, says its publisher**")

	put(t, filepath.Join(dir, moduleName), "module(name = \"app\")\nbazel_dep(name = \""+
		bazel.ModuleName(libFull)+"\", version = \""+libVersion+"\")\n")

	// An override written there may not wait for the next hourly read.
	before := hub.requests.Load()
	got := session.at(uri, libUse, "sure(1)")

	if says(proofLineOf(t, got)) && hub.requests.Load() == before {
		t.Error("the old read was repeated: " + got)
	}

	wantProof(t, session.read(uri, libUse, "sure(1)"), "proved, says its publisher**")
}

func TestHoverNotKnownForADamagedArchiveOrMissingClaims(t *testing.T) {
	t.Parallel()

	for name, damage := range map[string]func(*fetchtest.Hub){
		"damaged archive": func(hub *fetchtest.Hub) {
			hub.Mutate = func(path string, body []byte) []byte {
				if filepath.Base(path) == hub.Sum {
					return append(slices.Clone(body), 0)
				}

				return body
			}
		},
		"no claims": func(hub *fetchtest.Hub) { hub.DropClaims("acme/lib", libVersion) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			hub := newRtHub(t, "")
			dir := hub.project(t)
			damage(hub.hub)

			session := rtEditor(t, hub)
			uri := session.view(dir)
			neverProved(t, session.read(uri, libUse, "sure(1)"))
		})
	}
}

func TestHoverOfflineDatesWhatWasSaved(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	hub.cache, hub.state = t.TempDir(), t.TempDir()
	dir := hub.project(t)
	session := rtEditor(t, hub)
	uri := session.view(dir)
	wantProof(t, session.read(uri, libUse, "sure(1)"), "proved, says its publisher**")

	hub.offline.Store(true)

	before := hub.requests.Load()
	session = rtEditor(t, hub)
	uri = session.view(dir)
	wantProof(t, session.read(uri, libUse, "sure(1)"),
		"proved, says its publisher**", "saved "+time.Now().Format(time.DateOnly))

	hub.cache, hub.state = t.TempDir(), t.TempDir()
	session = rtEditor(t, hub)
	uri = session.view(dir)
	neverProved(t, session.read(uri, libUse, "sure(1)"))

	if after := hub.requests.Load(); after != before {
		t.Errorf("offline made %d requests", after-before)
	}
}

func TestHoverByRecheck(t *testing.T) {
	t.Parallel()

	hub := newRtHub(t, "")
	hub.state = t.TempDir()
	dir := hub.project(t)
	hub.recheck(t, "sure")

	session := rtEditor(t, hub)
	uri := session.view(dir)
	got := session.read(uri, libUse, "sure(1)")
	wantProof(t, got, "**Proved in 1.0.0** · re-checked by Rattlery · holds if you meet `requires`")

	if strings.Contains(got, "publisher") {
		t.Error(got)
	}
}

func rtSigner(t *testing.T) hybrid.Signer { //nolint:ireturn // hybrid returns the interface
	t.Helper()

	_, out, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	return out
}

// recheck adds a logged re-check whose signed verdict proves the names.
func (h *rtHub) recheck(t *testing.T, names ...string) {
	t.Helper()

	rootKey, checker := rtSigner(t), rtSigner(t)

	body, err := root.Sign(rootKey, &root.File{
		Format:  1,
		Version: 1,
		Root:    root.Keys{Keys: []hybrid.PublicKey{rootKey.Public()}},
		Hub: root.Hub{
			Origin:  logcheck.Origin,
			Keys:    []hybrid.PublicKey{h.hub.Keys.Hybrid},
			Retired: nil,
		},
		Recheck:   root.Keys{Keys: []hybrid.PublicKey{checker.Public()}},
		Release:   root.Keys{Keys: []hybrid.PublicKey{}},
		Witnesses: root.Witnesses{Keys: []string{}, Required: 0},
		Sources:   []root.Source{{API: "", Static: "https://files.example"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	verdict := recheck.Verdict{
		Kind:          recheck.KindVerdict,
		Name:          libFull,
		Version:       libVersion,
		SHA256:        "sha256:" + h.hub.Sum,
		CompilerHash:  "sha256:" + h.hub.Sum,
		ToolchainHash: "sha256:" + h.hub.Sum,
		Time:          "2026-01-02T03:04:05Z",
		Method:        recheck.Method,
		Properties:    nil,
	}
	for _, name := range names {
		verdict.Properties = append(verdict.Properties, recheck.Property{Name: name, Proved: true})
	}

	line, err := verdict.Encode()
	if err != nil {
		t.Fatal(err)
	}

	envelope, err := hybrid.Seal(checker, hybrid.ContextStatement, line)
	if err != nil {
		t.Fatal(err)
	}

	index := h.hub.Append(t, fmt.Sprintf(
		`{"kind":"recheck","name":%q,"version":%q,"sha256":%q,"result":"match","total":1}`,
		libFull, libVersion, h.hub.Sum,
	))
	h.hub.Verdict = string(line) + "\n" + string(envelope) + "\n"
	h.hub.Package = fmt.Sprintf(
		`{"versions":[{"version":%q,"tier":"proved","via":"ci",`+
			`"recheck":{"status":"rechecked","proved":3,"total":3,"log_index":%d}}]}`, libVersion, index,
	)
	h.keys = []hybrid.PublicKey{rootKey.Public()}
	h.serve(body)
}

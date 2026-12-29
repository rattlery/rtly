package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/mcp"
)

const (
	hexName = "github.com/acme/hex"
	hexAt   = "github.com/acme/seeds/hex"
)

type addressHub struct {
	live *fetchtest.Hub
	at   []string
	mu   sync.Mutex
}

// newAddressHub is a hub with acme/hex that answers /v0/address as the server does.
func newAddressHub(t *testing.T, answers map[string][]string) *addressHub {
	t.Helper()

	pkg := fetchtest.TarFiles(t, "module one\n", "{}", map[string]string{buildBazel: oneLibrary})
	served := &addressHub{live: fetchtest.New(t, "github.com/acme", "hex", map[string][]byte{
		ver100: pkg, "1.2.0": pkg,
	}), at: nil, mu: sync.Mutex{}}
	inner := served.live.Server.Config.Handler
	front := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v0/address" || answers == nil {
			inner.ServeHTTP(resp, req)

			return
		}

		address := req.URL.Query().Get("at")

		served.mu.Lock()
		served.at = append(served.at, address)
		served.mu.Unlock()

		names := answers[address]

		switch len(names) {
		case 0:
			http.NotFound(resp, req)
		case 1:
			reply(t, resp, asJSON(t, map[string]any{keyName: names[0]}))
		default:
			resp.WriteHeader(http.StatusConflict)
			reply(t, resp, asJSON(t, map[string]any{"error": "several", "names": names}))
		}
	}))
	t.Cleanup(front.Close)

	served.live.Server = front
	pointAt(t, served.live)
	t.Chdir(t.TempDir())

	return served
}

func asJSON(t *testing.T, value any) string {
	t.Helper()

	text, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}

	return string(text)
}

func (h *addressHub) asked() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.at
}

func fileText(t *testing.T, name string) string {
	t.Helper()

	text, err := os.ReadFile(name) //nolint:gosec // files of the test itself
	if err != nil {
		t.Fatal(err)
	}

	return string(text)
}

func lockRows(t *testing.T, names ...string) {
	t.Helper()

	rows := make([]string, 0, len(names))

	for _, name := range names {
		rows = append(rows, "[[package]]\nname = \""+name+"\"\nversion = \"1.0.0\"\nsha256 = \""+
			strings.Repeat("a", 64)+"\"\ndirect = true\n")
	}

	writeFile(t, lock.FileName, strings.Join(rows, ""))
}

func quietEnv(t *testing.T, served *addressHub) env {
	t.Helper()

	deps := testEnv(io.Discard)
	deps.client = &hub.Client{
		Base: served.live.Server.URL, HTTP: served.live.Server.Client(),
		Note: nil, Renew: nil, NoteAfter: 0, Quiet: 0, Answer: 0,
	}

	return deps
}

func TestAddByFolderAddressLocksTheName(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := newAddressHub(t, map[string][]string{hexAt: {hexName}})

	writeFile(t, moduleFile, appModule)
	writeFile(t, buildBazel, "rattle_library(name = \"app\", deps = [])\n")

	code, out, errText := runCLI(t, "add", "github.com/Acme/Seeds/hex")
	if code != 0 ||
		!strings.Contains(out, "github.com/Acme/Seeds/hex is the package "+hexName+".") {
		t.Fatal(code, out, errText)
	}

	if asked := served.asked(); len(asked) != 1 || asked[0] != hexAt {
		t.Fatal(asked)
	}

	for _, name := range []string{lock.FileName, "rtly.toml"} {
		text := fileText(t, name)
		if !strings.Contains(text, hexName) || strings.Contains(strings.ToLower(text), "seeds") {
			t.Fatal(name, text)
		}
	}

	build := fileText(t, buildBazel)
	if !strings.Contains(build, "@"+bazel.ModuleName(hexName)) ||
		strings.Contains(strings.ToLower(build), "seeds") {
		t.Fatal(build)
	}
}

func TestAnotherOwnersAnswerIsRefused(t *testing.T) { //nolint:paralleltest // t.Chdir
	newAddressHub(t, map[string][]string{hexAt: {"github.com/mallory/hex"}})

	code, out, errText := runCLI(t, "add", hexAt)
	if code == 0 || !strings.Contains(errText, "not a package of that account") {
		t.Fatal(code, out, errText)
	}

	_, err := os.Stat(lock.FileName)
	if err == nil {
		t.Fatal("the lock was written: " + fileText(t, lock.FileName))
	}
}

func TestFolderAddressOnAnOldHub(t *testing.T) { //nolint:paralleltest // t.Chdir
	newAddressHub(t, nil)

	code, _, errText := runCLI(t, "add", hexAt)
	if code != exitUsage || !strings.Contains(errText, "knows no package at this address") ||
		!strings.Contains(errText, "rtly search hex") {
		t.Fatal(code, errText)
	}

	code, out, errText := runCLI(t, "add", hexName)
	if code != 0 {
		t.Fatal(code, out, errText)
	}
}

func TestFolderAddressOnAHubThatCannotLookItUp(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := newAddressHub(t, nil)
	inner := served.live.Server.Config.Handler
	served.live.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/" {
				reply(t, resp, `{"routes":["GET /v0/search"]}`)

				return
			}

			inner.ServeHTTP(resp, req)
		})

	code, _, errText := runCLI(t, "add", hexAt)
	if code != exitUsage || strings.Contains(errText, "knows no package") ||
		!strings.Contains(errText, "this hub cannot look up folder addresses yet") ||
		!strings.Contains(errText, "rtly search hex") {
		t.Fatal(code, errText)
	}
}

func TestFolderAddressWithVersion(t *testing.T) { //nolint:paralleltest // t.Chdir
	newAddressHub(t, map[string][]string{hexAt: {hexName}})

	code, out, errText := runCLI(t, "add", hexAt+"@v"+ver100)
	if code != 0 || !strings.Contains(fileText(t, lock.FileName), `version = "`+ver100+`"`) {
		t.Fatal(code, out, errText)
	}

	code, out, errText = runCLI(t, "remove", hexAt+"@"+ver100)
	if code != 0 || strings.Contains(fileText(t, "rtly.toml"), hexName) {
		t.Fatal(code, out, errText)
	}

	mustRun(t, "add", hexName+"@"+ver100)

	code, out, errText = runCLI(t, "update", hexAt)
	if code != 0 || !strings.Contains(out, "is the package "+hexName) {
		t.Fatal(code, out, errText)
	}
}

func TestFolderAddressOffline(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := newAddressHub(t, map[string][]string{hexAt: {hexName}})
	lockRows(t, hexName, "github.com/other/thing")

	for _, args := range [][]string{{"--offline", cmdAdd, hexAt}, {"why", hexAt}} {
		code, out, errText := runCLI(t, args...)
		if code != exitUsage || !strings.Contains(errText, "Name one in rtly.lock: "+hexName) ||
			strings.Contains(errText, "other/thing") {
			t.Fatal(args, code, out, errText)
		}
	}

	if asked := served.asked(); len(asked) != 0 {
		t.Fatal(asked)
	}
}

func mcpSession(t *testing.T, hubURL string) *sdk.ClientSession {
	t.Helper()

	serverT, clientT := sdk.NewInMemoryTransports()

	session, err := (&mcp.Server{Backend: nil, Hub: hubURL, Version: ""}).New().
		Connect(t.Context(), serverT, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = session.Close() }) //nolint:errcheck // test teardown

	info := &sdk.Implementation{
		Name: "test", Version: "1", Title: "", Description: "", WebsiteURL: "", Icons: nil,
	}

	client, err := sdk.NewClient(info, nil).Connect(t.Context(), clientT, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = client.Close() }) //nolint:errcheck // test teardown

	return client
}

func TestInfoAndMCPByFolderAddress(t *testing.T) { //nolint:paralleltest // t.Chdir
	newAddressHub(t, map[string][]string{hexAt: {hexName}})

	code, out, errText := runCLI(t, "info", hexAt, "--json")
	if code != 0 || !json.Valid([]byte(out)) || !strings.Contains(out, hexName) ||
		!strings.Contains(errText, hexAt+" is the package "+hexName) {
		t.Fatal(code, out, errText)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/v0/address", func(resp http.ResponseWriter, _ *http.Request) {
		reply(t, resp, `{"name":"`+hexName+`"}`)
	})
	mux.HandleFunc("/v0/packages/"+hexName, func(resp http.ResponseWriter, _ *http.Request) {
		reply(t, resp, `{"name":"hex","versions":[{"version":"`+ver100+`","claims":{}}]}`)
	})

	site := httptest.NewServer(mux)
	t.Cleanup(site.Close)

	session := mcpSession(t, site.URL)

	askByAddress(t, session, "inspect", hexAt+" is the package "+hexName)
	askByAddress(t, session, "info", hexName)
}

func askByAddress(t *testing.T, session *sdk.ClientSession, tool, want string) {
	t.Helper()

	res, err := session.CallTool(t.Context(), &sdk.CallToolParams{
		Meta: nil, Name: tool, Arguments: map[string]any{keyName: hexAt},
		InputResponses: nil, RequestState: "",
	})
	if err != nil {
		t.Fatal(tool, err)
	}

	said := asJSON(t, res.Content)
	if res.IsError || !strings.Contains(said, want) {
		t.Fatal(tool, said)
	}
}

func TestGitLabNameWhenLookupFails(t *testing.T) { //nolint:paralleltest // t.Chdir
	const name = "gitlab.com/acme/tools/sub/hex"

	served := newAddressHub(t, map[string][]string{
		"gitlab.com/acme/repo/folder/x": {"gitlab.com/mallory/x"},
		"gitlab.com/acme/two/folder/x":  {"gitlab.com/acme/x", "gitlab.com/acme/two/x"},
	})

	for _, typed := range []string{name, "gitlab.com/acme/repo/folder/x"} {
		args := []string{cmdAdd, typed + "@v1.2.0"}

		err := byAddress(t.Context(), quietEnv(t, served), args)
		if err != nil || args[1] != typed+"@v1.2.0" {
			t.Fatal(args, err)
		}
	}

	code, _, errText := runCLI(t, "add", "gitlab.com/acme/two/folder/x")
	if code != exitUsage || !strings.Contains(errText, "fits several packages") {
		t.Fatal(code, errText)
	}

	lockRows(t, name)

	before := len(served.asked())

	err := byAddress(t.Context(), quietEnv(t, served), []string{"info", name})
	if err != nil || len(served.asked()) != before {
		t.Fatal(err, served.asked())
	}
}

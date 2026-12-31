package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hubkeys"
	"github.com/rattlery/rtly/internal/lsp"
	"github.com/rattlery/rtly/internal/projlock"
	"github.com/zalando/go-keyring"
)

// With this set to the test hub's key, the test binary is rtly, which "rtly lsp" runs itself.
const asRtlyEnv = "RTLY_TEST_AS_RTLY"

const (
	editorPatience = time.Minute
	otherFull      = "github.com/acme/other"
	calledFile     = "lib.rt"
	uriKey         = "uri"
	argumentsKey   = "arguments"
	commandKey     = "command"
	mainSource     = "use acme__lib::{sure};\nfn main() {\n    sure(1);\n}\n"
)

func asRtly(key string) int {
	hubkeys.HybridKeyText = key

	keyring.MockInit()

	thisHome = homeIn(filepath.Join(os.Getenv("RTLY_CACHE"), "home"))

	return run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
}

type session struct {
	t    *testing.T
	in   *io.PipeWriter
	got  chan map[string]any
	code chan int
	last int
}

// startSession runs "rtly lsp" as an editor does, with the project open.
func startSession(t *testing.T, dir string) *session {
	t.Helper()

	return startSessionWith(t, map[string]any{"rootUri": fileOf(dir)}, new(any))
}

// startSessionWith also keeps what the server says of itself.
func startSessionWith(t *testing.T, params map[string]any, said *any) *session {
	t.Helper()

	stdin, input := io.Pipe()
	out, stdout := io.Pipe()
	self := &session{
		t:    t,
		in:   input,
		got:  make(chan map[string]any, 64),
		code: make(chan int, 1),
		last: 0,
	}

	go func() {
		self.code <- run(context.Background(), []string{cmdLSP}, stdin, stdout, io.Discard)

		_ = stdout.Close() //nolint:errcheck // a pipe
	}()

	go readMessages(out, self.got)

	t.Cleanup(func() { _ = input.Close() }) //nolint:errcheck // a pipe

	*said = self.answer(self.ask("initialize", params))

	return self
}

func readMessages(out io.Reader, got chan<- map[string]any) {
	defer close(got)

	input := bufio.NewReader(out)
	headers := textproto.NewReader(input)

	for {
		header, err := headers.ReadMIMEHeader()
		if err != nil {
			return
		}

		length, err := strconv.Atoi(header.Get("Content-Length"))
		if err != nil {
			return
		}

		body := make([]byte, length)

		var message map[string]any

		_, err = io.ReadFull(input, body)
		if err != nil || json.Unmarshal(body, &message) != nil {
			return
		}

		got <- message
	}
}

func fileOf(path string) string {
	uri := new(url.URL)
	uri.Scheme, uri.Path = "file", "/"+strings.TrimPrefix(filepath.ToSlash(path), "/")

	return uri.String()
}

func (s *session) send(message map[string]any) {
	s.t.Helper()

	message["jsonrpc"] = "2.0"

	body, err := json.Marshal(message)
	if err != nil {
		s.t.Fatal(err)
	}

	_, err = io.WriteString(
		s.in,
		"Content-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"+string(body),
	)
	if err != nil {
		s.t.Fatal(err)
	}
}

func (s *session) ask(method string, params any) int {
	s.t.Helper()
	s.last++
	s.send(map[string]any{"id": s.last, "method": method, "params": params})

	return s.last
}

// until reads messages until one is wanted.
func (s *session) until(wanted func(map[string]any) bool) map[string]any {
	s.t.Helper()

	late := time.After(editorPatience)

	for {
		select {
		case message, open := <-s.got:
			if !open {
				s.t.Fatal("the server ended")
			}

			if wanted(message) {
				return message
			}
		case <-late:
			s.t.Fatal("the server said nothing")
		}
	}
}

func (s *session) answer(id int) any {
	s.t.Helper()

	message := s.until(func(one map[string]any) bool {
		return one["method"] == nil && one["id"] == float64(id)
	})
	if failure := message["error"]; failure != nil {
		s.t.Fatal(failure)
	}

	return message["result"]
}

func (s *session) open(path, text string) string {
	s.t.Helper()

	uri := fileOf(path)
	s.send(map[string]any{"method": "textDocument/didOpen", "params": map[string]any{
		"textDocument": map[string]any{uriKey: uri, "text": text, cmdVersion: 1},
	}})

	return uri
}

// openManifest returns once the project has been read.
func (s *session) openManifest(dir, text string) string {
	s.t.Helper()

	uri := s.open(filepath.Join(dir, "rtly.toml"), text)
	s.until(
		func(one map[string]any) bool { return one["method"] == "textDocument/publishDiagnostics" },
	)

	return uri
}

func place(uri string, line, character int) map[string]any {
	position := map[string]any{"line": line, "character": character}

	return map[string]any{
		"textDocument": map[string]any{uriKey: uri},
		"position":     position,
		"range":        map[string]any{"start": position, "end": position},
	}
}

func (s *session) hover(uri string, line, character int) string {
	s.t.Helper()

	body, err := json.Marshal(s.answer(s.ask("textDocument/hover", place(uri, line, character))))
	if err != nil {
		s.t.Fatal(err)
	}

	return string(body)
}

func editorHub(t *testing.T) *fetchtest.Hub {
	t.Helper()

	release := func(version string) fetchtest.Release {
		return fetchtest.Release{
			Time: time.Now().Add(-400 * time.Hour), Claims: provedClaims,
			Data: fetchtest.TarFiles(t, "module a // "+version+"\n", "{}", map[string]string{
				calledFile: "pub fn sure(n: u32) -> u32 ensures { result == n } { n }\n",
			}),
		}
	}
	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: release(ver100), "1.0.1": release("1.0.1"), ver102: release(ver102),
	})
	hub.AddPackage(t, "acme", "other", map[string][]byte{ver100: fetchtest.Tar(t)})
	hub.Package = `{"versions":[{"version":"1.0.0","tier":"proved","via":"ci"},` +
		`{"version":"1.0.1","tier":"proved","via":"ci"},{"version":"1.0.2","tier":"proved","via":"ci"}]}`

	return hub
}

// editorProject is a project that has locked 1.0.0 and then takes this rtly.toml.
func editorProject(t *testing.T, hub *fetchtest.Hub, manifest string) string {
	t.Helper()

	runHub(t, hub)

	key, err := hub.Keys.Hybrid.MarshalText()
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv(asRtlyEnv, string(key))
	mustRun(t, cmdAdd, libName+"@1.0.0")
	writeFile(t, "rtly.toml", manifest)
	writeFile(t, "main.rt", mainSource)

	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	return dir
}

func readProjectFile(t *testing.T, name string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Clean(name))
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

type fixCommand struct {
	Command   string            `json:"command"`
	Arguments []lsp.CommandArgs `json:"arguments"`
}

type quickFix struct {
	Command *fixCommand `json:"command"`
	Title   string      `json:"title"`
}

func (s *session) quickFixes(uri string, column int) []quickFix {
	s.t.Helper()

	var offered []quickFix

	body, err := json.Marshal(s.answer(s.ask("textDocument/codeAction", place(uri, 0, column))))
	if err != nil || json.Unmarshal(body, &offered) != nil {
		s.t.Fatal(err, string(body))
	}

	return offered
}

// run runs every offered fix that is a command and returns their titles.
func (s *session) run(fixes []quickFix) map[string]bool {
	s.t.Helper()

	ran := map[string]bool{}

	for _, fix := range fixes {
		if fix.Command == nil {
			continue
		}

		result, ok := s.answer(s.ask("workspace/executeCommand", map[string]any{
			commandKey: fix.Command.Command, argumentsKey: fix.Command.Arguments,
		})).(map[string]any)
		if !ok || result["error"] != nil {
			s.t.Fatal(fix.Title, result)
		}

		ran[fix.Title] = true
		s.t.Log(fix.Title, "->", readProjectFile(s.t, "rtly.toml"))
	}

	return ran
}

//nolint:paralleltest // t.Chdir
func TestAnEditorsQuickFixesRunRtlyAndChangeRtlyToml(t *testing.T) {
	hub := editorHub(t)
	manifest := "dependencies = [\"" + libName + "@^1.0\", \"" + otherFull + "\"]\n"
	dir := editorProject(t, hub, manifest)
	hub.Advisories = `{"advisories":[{"id":"RTLY-9","name":"` + libName +
		`","versions":["1.0.0","1.0.2"],"severity":"critical","summary":"backdoor","url":""}]}`
	editor := startSession(t, dir)
	uri := editor.openManifest(dir, manifest)

	ran := editor.run(editor.quickFixes(uri, strings.Index(manifest, otherFull)+1))

	pin := "Move off " + libName + " 1.0.0 to 1.0.1: pin it in rtly.toml"
	if !ran[pin] || !ran["Add "+otherFull] {
		t.Fatal("fixes run:", ran)
	}

	written, locked := readProjectFile(t, "rtly.toml"), readProjectFile(t, "rtly.lock")
	if written == manifest || !strings.Contains(written, "1.0.1") ||
		!strings.Contains(locked, `version = "1.0.1"`) || !strings.Contains(locked, otherFull) {
		t.Error(written, locked)
	}
}

//nolint:paralleltest // t.Chdir
func TestHoverAnswersInRattleAndInRtlyTomlInOneSession(t *testing.T) {
	manifest := "dependencies = [\"" + libName + "@^1.0\"]\n"
	dir := editorProject(t, editorHub(t), manifest)
	editor := startSession(t, dir)
	toml := editor.openManifest(dir, manifest)
	source := editor.open(filepath.Join(dir, "main.rt"), mainSource)

	for range 2 {
		if got := editor.hover(source, 2, 5); !strings.Contains(got, "pub fn sure") ||
			!strings.Contains(got, "Not proved in 1.0.0") {
			t.Error("in main.rt:", got)
		}

		if got := editor.hover(toml, 0, 20); !strings.Contains(got, libName) ||
			!strings.Contains(got, "** 1.0.0") {
			t.Error("in rtly.toml:", got)
		}
	}
}

// heldHub holds every request, once told to, until its client gives it up.
func heldHub(hub *fetchtest.Hub) (*atomic.Bool, *atomic.Int64) {
	hold, held := new(atomic.Bool), new(atomic.Int64)
	served := hub.Server.Config.Handler
	hub.Server.Config.Handler = http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if !hold.Load() {
			served.ServeHTTP(resp, req)

			return
		}

		_, _ = io.Copy(io.Discard, req.Body) //nolint:errcheck // so that a hang up is seen

		held.Add(1)
		<-req.Context().Done()
		held.Add(-1)
	})

	return hold, held
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()

	for deadline := time.Now().Add(editorPatience); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

// startWork leaves a search waiting for the hub and a write waiting for another rtly.
func (s *session) startWork(dir string, held *atomic.Int64) {
	s.t.Helper()

	command := func(name string, args lsp.CommandArgs) {
		args.Folder = fileOf(dir)
		s.ask("workspace/executeCommand", map[string]any{
			"command": name, argumentsKey: []lsp.CommandArgs{args},
		})
	}
	before := held.Load()

	var args lsp.CommandArgs

	args.Query = ownerName
	command(lsp.CommandSearch, args)
	eventually(s.t, "the search never asked the hub", func() bool { return held.Load() > before })

	args.Query, args.Packages = "", []string{otherFull}
	command(lsp.CommandAdd, args)
	time.Sleep(time.Second)
}

//nolint:paralleltest // t.Chdir
func TestClosingStdinEndsTheSessionWithRequestsRunning(t *testing.T) {
	hub := editorHub(t)
	hold, held := heldHub(hub)
	manifest := "dependencies = [\"" + libName + "@^1.0\"]\n"
	dir := editorProject(t, hub, manifest)

	release, err := projlock.Take(t.Context(), projectLockPath, "rtly add", func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	editor := startSession(t, dir)

	hold.Store(true)
	editor.open(filepath.Join(dir, "rtly.toml"), manifest)
	source := editor.open(filepath.Join(dir, "main.rt"), mainSource)
	editor.hover(source, 2, 5)

	eventually(t, "the background reads never asked the hub",
		func() bool { return held.Load() > 0 })
	editor.startWork(dir, held)

	err = editor.in.Close()
	if err != nil {
		t.Fatal(err)
	}

	select {
	case code := <-editor.code:
		if code != exitOK {
			t.Error("exit", code)
		}
	case <-time.After(editorPatience):
		t.Fatal("still running after its input ended")
	}

	// A request to the hub ends only once whoever made it, this process or a child, gave it up.
	eventually(t, "something still waits for the hub", func() bool { return held.Load() == 0 })

	if got := readProjectFile(t, "rtly.toml"); got != manifest {
		t.Error("the waiting write ran:", got)
	}
}

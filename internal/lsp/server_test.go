package lsp_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/lsp"
)

const (
	fakeEnv      = "LSP_TEST_FAKE_RTLY"
	offline      = "offline"
	folderKey    = "folder"
	cancelled    = "cancel"
	shutDown     = "shutdown"
	textDocument = "textDocument"
	uriKey       = "uri"
	rootKey      = "rootUri"
	workspaceKey = "workspace"
	manifestFile = "rtly.toml"
	patient      = 30 * time.Second
	hangs        = "hang"
	deaf         = "deaf"
	shouts       = "shout"
	methodField  = "method"
	textField    = "text"
	initOptions  = "initializationOptions"
	moduleName   = "MODULE.bazel"
	rcName       = ".bazelrc"
	saidTrusted  = "trusted"
)

// TestMain makes the test binary stand in for rtly when a session starts it as a child.
func TestMain(m *testing.M) { //nolint:cyclop // one case for each stand-in
	switch os.Getenv(fakeEnv) {
	case "":
		m.Run()
	case "sleep":
		time.Sleep(time.Hour)
	case "slow":
		slowWrite()
	case "page":
		standInPage(os.Args[1:])
	case "half", "lock", "flood", "network", hangs, deaf, shouts, anttKind:
		standIn(os.Getenv(fakeEnv))
	case "format":
		standInFormatter(os.Args[1:])
	case "broken":
		_, _ = fmt.Fprintln(os.Stderr, "rtly: it broke")

		os.Exit(1)
	default:
		dir, err := os.Getwd()
		if err != nil {
			os.Exit(1)
		}

		reply, err := json.Marshal(map[string]any{
			"dir": dir, "args": os.Args[1:], offline: os.Getenv(agent.OfflineEnv),
			"window": opensWindows(), "mirror": os.Getenv("RTLY_MIRROR"),
		})
		if err != nil {
			os.Exit(1)
		}

		_, _ = os.Stdout.Write(reply) //nolint:errcheck // the parent reads it

		os.Exit(1)
	}
}

type ran struct {
	Dir     string   `json:"dir"`
	Offline string   `json:"offline"`
	Mirror  string   `json:"mirror"`
	Args    []string `json:"args"`
	Window  bool     `json:"window"`
}

type errorCode int

type editor struct {
	t     *testing.T
	in    *io.PipeWriter
	got   chan map[string]any
	ended chan error
	last  int
}

func child(t *testing.T) lsp.Child {
	t.Helper()

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	return lsp.Child{Program: self}
}

func start(t *testing.T, setup func(*lsp.Server)) *editor {
	t.Helper()

	return startIn(t, func(dir string) string {
		for at := dir; at != filepath.Dir(at); at = filepath.Dir(at) {
			_, err := os.Stat(filepath.Join(at, manifestFile))
			if err == nil {
				return at
			}
		}

		return dir
	}, setup)
}

// startIn starts a server that takes the folder of a project from projectDir.
func startIn(t *testing.T, projectDir func(string) string, setup func(*lsp.Server)) *editor {
	t.Helper()

	server := lsp.New("dev", child(t), projectDir)
	if setup != nil {
		setup(server)
	}

	input, send := io.Pipe()
	receive, out := io.Pipe()
	self := &editor{
		t:     t,
		in:    send,
		got:   make(chan map[string]any, 100),
		ended: make(chan error, 1),
		last:  0,
	}

	go func() {
		self.ended <- server.Serve(t.Context(), input, out)

		_ = out.Close() //nolint:errcheck // a pipe
	}()

	go self.listen(bufio.NewReader(receive))

	t.Cleanup(func() { _ = send.Close() }) //nolint:errcheck // a pipe

	return self
}

func (e *editor) listen(input *bufio.Reader) {
	defer close(e.got)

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

		_, err = io.ReadFull(input, body)
		if err != nil {
			return
		}

		var message map[string]any

		if json.Unmarshal(body, &message) != nil {
			return
		}

		e.got <- message
	}
}

func (e *editor) raw(body string) {
	e.t.Helper()

	_, err := fmt.Fprintf(e.in, "Content-Length: %d\r\n\r\n%s", len(body), body)
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *editor) send(message map[string]any) {
	e.t.Helper()

	message["jsonrpc"] = "2.0"

	body, err := json.Marshal(message)
	if err != nil {
		e.t.Fatal(err)
	}

	e.raw(string(body))
}

func (e *editor) notify(method string, params any) {
	e.t.Helper()
	e.send(map[string]any{methodField: method, "params": params})
}

func (e *editor) ask(method string, params any) int {
	e.t.Helper()
	e.last++
	e.send(map[string]any{"id": e.last, "method": method, "params": params})

	return e.last
}

func (e *editor) next() map[string]any {
	e.t.Helper()

	select {
	case message, ok := <-e.got:
		if !ok {
			e.t.Fatal("the server closed")
		}

		return message
	case <-time.After(patient):
		e.t.Fatal("no message")

		return nil
	}
}

// reply gives the next answer. A notification can come before it at any time.
func (e *editor) reply() map[string]any {
	e.t.Helper()

	for {
		if got := e.next(); got[methodField] == nil {
			return got
		}
	}
}

// call asks and gives the answer, with the code of the error or zero.
func (e *editor) call(method string, params any) (map[string]any, errorCode) {
	e.t.Helper()

	id := e.ask(method, params)
	answer := e.reply()

	if got, ok := answer["id"].(float64); !ok || int(got) != id {
		e.t.Fatalf("want the answer to %d, got %v", id, answer)
	}

	if failure, ok := answer["error"].(map[string]any); ok {
		code, isNumber := failure["code"].(float64)
		if !isNumber {
			e.t.Fatalf("an error without a code: %v", answer)
		}

		return answer, errorCode(code)
	}

	return answer, 0
}

func (e *editor) initialize(params map[string]any) map[string]any {
	e.t.Helper()

	answer, code := e.call("initialize", params)
	if code != 0 {
		e.t.Fatalf("initialize: %v", answer)
	}

	e.notify("initialized", map[string]any{})

	result, ok := answer["result"].(map[string]any)
	if !ok {
		e.t.Fatalf("initialize: %v", answer)
	}

	return result
}

func (e *editor) end() error {
	e.t.Helper()

	select {
	case err := <-e.ended:
		return err
	case <-time.After(patient):
		e.t.Fatal("the session did not end")

		return nil
	}
}

func uriOf(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	return "file://" + strings.ReplaceAll(path, " ", "%20")
}

func open(uri, text string) map[string]any {
	return map[string]any{textDocument: map[string]any{uriKey: uri, textField: text, verKey: 1}}
}

func TestInitializeAnswersAsRecorded(t *testing.T) {
	t.Parallel()

	recorded, err := os.ReadFile("testdata/initialize.json")
	if err != nil {
		t.Fatal(err)
	}

	var want map[string]any

	err = json.Unmarshal(recorded, &want)
	if err != nil {
		t.Fatal(err)
	}

	got := start(t, nil).initialize(map[string]any{})
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, recorded %v", got, want)
	}
}

func TestPositionEncodingAsTheEditorAsks(t *testing.T) {
	t.Parallel()

	for _, one := range []struct {
		want    lsp.Encoding
		offered []string
	}{
		{offered: []string{"utf-8", "utf-16"}, want: lsp.UTF8},
		{offered: []string{"utf-32", "utf-16", "utf-8"}, want: lsp.UTF16},
		{offered: []string{"utf-32"}, want: lsp.UTF16},
	} {
		got := start(t, nil).initialize(map[string]any{abilities: map[string]any{
			"general": map[string]any{"positionEncodings": one.offered},
		}})

		capabilities, ok := got[abilities].(map[string]any)
		if !ok || capabilities["positionEncoding"] != string(one.want) {
			t.Errorf("offered %v: %v", one.offered, got)
		}
	}
}

func TestLifecycle(t *testing.T) {
	t.Parallel()

	session := start(t, nil)
	if _, code := session.call("shutdown", nil); code != -32002 {
		t.Errorf("before initialize: %d", code)
	}

	session.initialize(map[string]any{})

	if _, code := session.call("initialize", map[string]any{}); code != -32600 {
		t.Errorf("initialize twice: %d", code)
	}

	if _, code := session.call("shutdown", nil); code != 0 {
		t.Errorf("shutdown: %d", code)
	}

	if _, code := session.call("textDocument/hover", nil); code != -32600 {
		t.Errorf("after shutdown: %d", code)
	}

	session.notify("exit", nil)

	err := session.end()
	if err != nil {
		t.Errorf("exit after shutdown: %v", err)
	}

	early := start(t, nil)
	early.notify("exit", nil)

	err = early.end()
	if !errors.Is(err, lsp.ErrNoShutdown) {
		t.Errorf("exit without shutdown: %v", err)
	}
}

func TestUnknownMessagesLeaveTheSessionRunning(t *testing.T) {
	t.Parallel()

	session := start(t, nil)
	session.initialize(map[string]any{})
	session.notify("custom/thing", []int{1})
	session.notify("$/setTrace", "verbose")
	session.notify("textDocument/didOpen", "not an object")
	session.send(map[string]any{"id": "theirs", "result": nil})

	if _, code := session.call("custom/ask", map[string]any{}); code != -32601 {
		t.Errorf("unknown request: %d", code)
	}

	session.raw("{half")

	if answer := session.reply(); answer["id"] != nil || answer["error"] == nil {
		t.Errorf("broken JSON: %v", answer)
	}

	if _, code := session.call("shutdown", nil); code != 0 {
		t.Errorf("shutdown: %d", code)
	}
}

func TestHalfTypedAndForeignFiles(t *testing.T) {
	t.Parallel()

	var server *lsp.Server

	heard := make(chan string, 10)
	session := start(t, func(s *lsp.Server) {
		server = s
		s.Listeners = append(s.Listeners, func(method, path string) {
			heard <- method + " " + filepath.Base(path)
		})
		s.Requests["test/wait"] = func(context.Context, json.RawMessage) (any, error) { return "ok", nil }
	})
	session.initialize(map[string]any{})

	dir := t.TempDir()
	manifest, other := uriOf(
		filepath.Join(dir, manifestFile),
	), uriOf(
		filepath.Join(dir, "Cargo.toml"),
	)

	session.notify("textDocument/didOpen", open(manifest, "[dependencies]\n\"github.com/a"))
	session.notify("textDocument/didOpen", open(other, "x = 1"))
	session.notify("textDocument/didOpen", open("untitled:rtly.toml", "x = 1"))
	session.notify("textDocument/didChange", map[string]any{
		textDocument: map[string]any{uriKey: manifest, "version": 2},
		changes:      []any{map[string]any{"text": "[depend"}},
	})
	session.call("test/wait", nil)

	doc, ok := server.Document(t.Context(), manifest)
	if !ok || doc.Text != "[depend" || doc.Version != 2 {
		t.Errorf("document %v %t", doc, ok)
	}

	if _, ok := server.Document(t.Context(), other); ok {
		t.Error("another TOML file is served")
	}

	closeAll(session, dir)

	if _, ok := server.Document(t.Context(), manifest); ok {
		t.Error("a closed document stays")
	}

	close(heard)

	var all []string
	for one := range heard {
		all = append(all, one)
	}

	want := "textDocument/didOpen rtly.toml,textDocument/didChange rtly.toml," +
		"textDocument/didSave rtly.toml,workspace/didChangeWatchedFiles rtly.lock," +
		"textDocument/didClose rtly.toml"
	if got := strings.Join(all, ","); got != want {
		t.Errorf("heard %s", got)
	}
}

// closeAll saves the manifest, changes two files on disk and closes the manifest.
func closeAll(session *editor, dir string) {
	session.t.Helper()

	manifest := uriOf(filepath.Join(dir, manifestFile))
	session.notify("textDocument/didSave", open(manifest, ""))
	session.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []any{
		map[string]any{uriKey: uriOf(filepath.Join(dir, "rtly.lock"))},
		map[string]any{uriKey: uriOf(filepath.Join(dir, "Cargo.toml"))},
	}})
	session.notify("textDocument/didClose", open(manifest, ""))
	session.call("test/wait", nil)
}

func TestWatchedFilesAreAskedForWhenTheEditorCan(t *testing.T) {
	t.Parallel()

	session := start(t, nil)
	session.initialize(map[string]any{abilities: map[string]any{workspaceKey: map[string]any{
		"didChangeWatchedFiles": map[string]any{"dynamicRegistration": true},
	}}})

	if got := session.next(); got["method"] != "client/registerCapability" {
		t.Errorf("got %v", got)
	}
}

// runs adds a request that runs rtly in the project of the folder it is given.
func runs(server *lsp.Server) {
	server.Requests["test/audit"] = func(ctx context.Context, params json.RawMessage) (any, error) {
		var args lsp.CommandArgs

		err := json.Unmarshal(params, &args)
		if err != nil {
			return nil, fmt.Errorf("params: %w", err)
		}

		dir, _ := server.ProjectDir(args.Folder)

		return server.Child.Run(ctx, dir, "audit")
	}
}

func inFolder(uri string) map[string]any { return map[string]any{folderKey: uri} }

func (e *editor) audit(folder string) ran {
	e.t.Helper()

	answer, code := e.call("test/audit", inFolder(folder))
	if code != 0 {
		e.t.Fatalf("audit: %v", answer)
	}

	raw, err := json.Marshal(answer["result"])
	if err != nil {
		e.t.Fatal(err)
	}

	var got ran

	err = json.Unmarshal(raw, &got)
	if err != nil {
		e.t.Fatal(err)
	}

	return got
}

func project(t *testing.T) string {
	t.Helper()

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	err = os.MkdirAll(filepath.Join(dir, "src"), 0o750)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, manifestFile), nil, 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}

	return dir
}

func TestEachOfTwoProjectsRunsInItsOwnFolder(t *testing.T) {
	t.Setenv(fakeEnv, "say")
	t.Setenv(agent.OfflineEnv, "")

	session := start(t, runs)
	session.initialize(map[string]any{})

	first, second := project(t), project(t)

	for dir, file := range map[string]string{
		first: filepath.Join(first, "src", "main.rt"), second: filepath.Join(second, "src"),
	} {
		got := session.audit(uriOf(file))
		if got.Dir != dir || strings.Join(got.Args, " ") != "audit --json" || got.Offline != "" {
			t.Errorf("%s: ran %+v", file, got)
		}

		if got.Window {
			t.Error("the child has a window")
		}
	}
}

func TestOfflineSettingReachesTheChild(t *testing.T) {
	t.Setenv(fakeEnv, "say")
	t.Setenv(agent.OfflineEnv, "")

	session := start(t, runs)
	session.initialize(map[string]any{initOptions: map[string]any{offline: true}})

	folder := uriOf(project(t))
	if got := session.audit(folder); got.Offline != "1" {
		t.Errorf("switched on: %+v", got)
	}

	session.notify("workspace/didChangeConfiguration", map[string]any{
		"settings": map[string]any{lsp.SettingsSection: map[string]any{offline: false}},
	})

	if got := session.audit(folder); got.Offline != "" {
		t.Errorf("switched off: %+v", got)
	}
}

func TestAChildWithoutAReplyIsAnError(t *testing.T) {
	t.Setenv(fakeEnv, "broken")

	session := start(t, runs)
	session.initialize(map[string]any{})

	answer, code := session.call("test/audit", inFolder(uriOf(project(t))))
	if code != -32603 || !strings.Contains(fmt.Sprint(answer), "it broke") {
		t.Errorf("got %v", answer)
	}
}

func TestACancelledAuditEndsItsChild(t *testing.T) {
	t.Setenv(fakeEnv, "sleep")

	for _, how := range []string{cancelled, shutDown, hungUp} {
		session := start(t, runs)
		session.initialize(map[string]any{})

		id := session.ask("test/audit", inFolder(uriOf(project(t))))

		// The child sleeps for an hour, and Run returns only once it has exited.
		switch how {
		case cancelled:
			session.notify("$/cancelRequest", map[string]any{"id": id})
		case shutDown:
			session.ask("shutdown", nil)
		default:
			_ = session.in.Close() //nolint:errcheck // a pipe

			err := session.end()
			if err != nil {
				t.Errorf("hang up: %v", err)
			}

			continue
		}

		failure, ok := session.reply()["error"].(map[string]any)
		if !ok || failure["code"] != float64(-32800) {
			t.Errorf("%s: %v", how, failure)
		}
	}
}

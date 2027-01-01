package lsp_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

const (
	anttText  = "abbrev pub zz : ℕ → ℕ\nzz n = zz n\n"
	hangAt    = 8
	goalAt    = 16
	goalWord  = "goal and context"
	hung      = "hung"
	saidWord  = "antt says"
	anttKind  = "antt"
	paramsKey = "params"
	saidKey   = "message"
	askWhere  = "textDocument/definition"
	queryKey  = "query"
	ours      = `"character":11`
)

func fakeAntt() {
	if len(os.Args) > 1 && os.Args[1] != "lsp" {
		fakeTold(os.Args[1], os.Args[len(os.Args)-1])

		return
	}

	input := bufio.NewReader(os.Stdin)
	headers := textproto.NewReader(input)

	for {
		header, err := headers.ReadMIMEHeader()
		if err != nil {
			return
		}

		length, _ := strconv.Atoi(header.Get("Content-Length")) //nolint:errcheck // the test's own
		body := make([]byte, length)

		_, err = io.ReadFull(input, body)
		if err != nil {
			return
		}

		var got map[string]any

		_ = json.Unmarshal(body, &got) //nolint:errcheck // the test's own

		fakeAnswer(got)
	}
}

func fakeTold(what, name string) {
	_, err := fmt.Fprintf(os.Stdout, "%s of %s\n", what, name)
	if err != nil {
		return
	}
}

func fakeSend(message map[string]any) {
	message["jsonrpc"] = "2.0"

	body, err := json.Marshal(message)
	if err != nil {
		return
	}

	_, err = fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(body), body)
	if err != nil {
		return
	}
}

func span(from, to int) map[string]any {
	return map[string]any{
		startKey: map[string]any{lineKey: 0, charKey: from},
		"end":    map[string]any{lineKey: 0, charKey: to},
	}
}

func inside(from map[string]any, key string) map[string]any {
	held, found := from[key].(map[string]any)
	if !found {
		return nil
	}

	return held
}

func fakeAnswer(got map[string]any) {
	params := inside(got, paramsKey)
	place := inside(params, position)

	uri, found := inside(params, textDocument)[uriKey].(string)
	if !found {
		uri = ""
	}

	answer := func(result any) { fakeSend(map[string]any{"id": got["id"], "result": result}) }

	switch got[methodField] {
	case "initialize":
		answer(map[string]any{"capabilities": map[string]any{
			"positionEncoding": utf16Name,
			"semanticTokensProvider": map[string]any{
				"legend": map[string]any{"tokenTypes": []string{"hole", "struct"}},
			},
		}})
	case "textDocument/didOpen":
		fakeFindings(uri)
	case "textDocument/hover":
		answer(fakeHover(place))
	case askWhere:
		if place[charKey] == float64(hangAt) {
			fakePublish(uri, map[string]any{saidKey: hung, rangeKey: span(0, 1)})

			return
		}

		answer(map[string]any{uriKey: uri, rangeKey: span(16, 17)})
	case "textDocument/formatting":
		answer([]any{map[string]any{rangeKey: span(16, 17), "newText": saidWord}})
	case "textDocument/semanticTokens/full":
		answer(map[string]any{"data": []int{0, 16, 1, 1, 0, 1, 0, 2, 0, 0}})
	default:
	}
}

func fakeHover(place map[string]any) map[string]any {
	said := saidWord
	if place[charKey] == float64(goalAt) {
		said = goalWord
	}

	return map[string]any{"contents": map[string]any{"kind": "markdown", "value": said}}
}

func fakePublish(uri string, found map[string]any) {
	fakeSend(map[string]any{
		methodField: "textDocument/publishDiagnostics",
		paramsKey:   map[string]any{uriKey: uri, diagnostics: []any{found}},
	})
}

func fakeFindings(uri string) {
	code := "TypeMismatch"
	if strings.Contains(uri, "loose") {
		code = "NoModule"
	}

	fakeSend(map[string]any{
		methodField: "textDocument/publishDiagnostics",
		paramsKey: map[string]any{uriKey: uri, diagnostics: []any{
			map[string]any{
				"code": code, "source": anttKind, saidKey: saidWord, rangeKey: span(16, 17),
			},
			map[string]any{"code": "Goal", rangeKey: span(16, 17)},
		}},
	})
}

type anttWorld struct {
	session *editor
	server  *lsp.Server
	uri     string
	starts  atomic.Int32
}

func anttOpen(t *testing.T, folder string, options map[string]any) *anttWorld {
	t.Helper()

	path := filepath.Join(t.TempDir(), folder, "Lib.antt")

	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err == nil {
		err = os.WriteFile(path, []byte(anttText), 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	world := &anttWorld{session: nil, server: nil, uri: uriOf(path), starts: atomic.Int32{}}
	world.session = start(t, func(server *lsp.Server) {
		server.ServeFeatures()
		lsp.UseAntt(server, func(ctx context.Context, args ...string) (*exec.Cmd, error) {
			world.starts.Add(1)

			cmd := exec.CommandContext(ctx, self, args...) //nolint:gosec // this test binary

			cmd.Env = append(os.Environ(), fakeEnv+"="+anttKind)

			return cmd, nil
		})
		world.server = server
	})
	world.session.initialize(options)
	world.session.notify("textDocument/didOpen", open(world.uri, anttText))

	return world
}

func trusting(encoding string) map[string]any {
	return map[string]any{
		initOptions: map[string]any{saidTrusted: true},
		abilities: map[string]any{
			shapeGeneral: map[string]any{positionKey: []string{encoding}},
		},
	}
}

// result asks and gives the result as text, past any notification.
func (w *anttWorld) result(t *testing.T, id int) string {
	t.Helper()

	for {
		got := w.session.next()
		if number, ok := got["id"].(float64); !ok || int(number) != id || got[methodField] != nil {
			continue
		}

		body, err := json.Marshal(got["result"])
		if err != nil {
			t.Fatal(err)
		}

		return string(body)
	}
}

func (w *anttWorld) ask(t *testing.T, method string, line, character int) string {
	t.Helper()

	return w.result(t, w.session.ask(method, map[string]any{
		textDocument: map[string]any{uriKey: w.uri},
		position:     map[string]any{lineKey: line, charKey: character},
		"options":    map[string]any{},
	}))
}

func (w *anttWorld) told(t *testing.T, word string) {
	t.Helper()

	for {
		got := w.session.next()

		body, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}

		if strings.Contains(string(body), word) {
			return
		}
	}
}

func wantsText(t *testing.T, got string, parts ...string) {
	t.Helper()

	for _, part := range parts {
		if !strings.Contains(got, part) {
			t.Fatalf("want %s in %s", part, got)
		}
	}
}

func TestAnttAnswersForItsFiles(t *testing.T) {
	t.Parallel()

	world := anttOpen(t, "project", trusting(utf16Name))
	world.told(t, "TypeMismatch")

	wantsText(t, world.ask(t, "textDocument/hover", 0, 0), saidWord)
	wantsText(t, world.ask(t, askWhere, 0, 0), `"character":16`, "Lib.antt")
	wantsText(t, world.ask(t, "textDocument/formatting", 0, 0), saidWord)
	wantsText(t, world.ask(t, "textDocument/semanticTokens/full", 0, 0), `"data":[0,16,1,`)
}

func TestAnttPositionsCountAsTheEditorDoes(t *testing.T) {
	t.Parallel()

	world := anttOpen(t, "project", trusting("utf-8"))
	world.told(t, `"end":{"character":19,"line":0}`)

	wantsText(t, world.ask(t, askWhere, 0, 0), `"end":{"character":19,"line":0}`)
	wantsText(t, world.ask(t, "textDocument/semanticTokens/full", 0, 0), `"data":[0,16,3,`)
}

func TestKilledAnttGivesOurAnswersBack(t *testing.T) {
	t.Parallel()

	world := anttOpen(t, "project", trusting(utf16Name))
	world.told(t, "TypeMismatch")

	number := world.session.ask(askWhere, map[string]any{
		textDocument: map[string]any{uriKey: world.uri},
		position:     map[string]any{lineKey: 1, charKey: 7},
	})
	wantsText(t, world.result(t, number), `"character":16`)

	number = world.session.ask(askWhere, map[string]any{
		textDocument: map[string]any{uriKey: world.uri},
		position:     map[string]any{lineKey: 1, charKey: hangAt},
	})
	world.told(t, hung)
	lsp.KillAntt(world.server)

	wantsText(t, world.result(t, number), ours)

	if world.starts.Load() != 1 {
		t.Fatalf("antt started %d times", world.starts.Load())
	}
}

func TestAFileOutsideAnAnttProjectStaysOurs(t *testing.T) {
	t.Parallel()

	world := anttOpen(t, "loose", trusting(utf16Name))

	wantsText(t, world.ask(t, askWhere, 1, 7), ours)
	wantsText(t, world.ask(t, "textDocument/formatting", 0, 0), saidWord)
}

func TestNoAnttInAFolderThatIsNotTrusted(t *testing.T) {
	t.Parallel()

	world := anttOpen(t, "project", map[string]any{})
	world.ask(t, "textDocument/hover", 0, 0)
	world.ask(t, "textDocument/formatting", 0, 0)

	if world.starts.Load() != 0 {
		t.Fatalf("antt started %d times", world.starts.Load())
	}
}

func TestHoverInAClauseShowsTheGoalsOfItsHoles(t *testing.T) {
	t.Parallel()

	world := anttOpen(t, "project", trusting(utf16Name))
	world.told(t, "TypeMismatch")

	wantsText(t, world.ask(t, "textDocument/hover", 0, 0), saidWord, goalWord)

	if got := world.ask(t, "textDocument/hover", 1, 0); strings.Contains(got, goalWord) {
		t.Fatal("a goal of another clause: " + got)
	}
}

func TestAnttSaysTypesAndNormalForms(t *testing.T) {
	t.Parallel()

	world := anttOpen(t, "project", trusting(utf16Name))
	world.told(t, "TypeMismatch")

	offered := world.result(t, world.session.ask("textDocument/codeAction", map[string]any{
		textDocument: map[string]any{uriKey: world.uri},
		rangeKey:     span(11, 11),
		"context":    map[string]any{diagnostics: []any{}},
	}))
	wantsText(t, offered, "rattlery.server.anttType", "rattlery.server.anttNormalForm")

	for name, want := range map[string]string{
		"rattlery.server.anttType":       "zz : type of zz",
		"rattlery.server.anttNormalForm": "zz = nf of zz",
	} {
		wantsText(
			t,
			world.result(
				t,
				world.session.ask("workspace/executeCommand", command(name, map[string]any{
					folderKey: world.uri, queryKey: "zz",
				})),
			),
			want,
		)
	}
}

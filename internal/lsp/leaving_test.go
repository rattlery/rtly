package lsp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/lsp"
)

// hangingWrite stands in for an rtly that hangs with the lock taken, and stops when told to.
func hangingWrite() {
	running, stop := context.WithCancel(context.Background())
	defer stop()

	lsp.UntilStdinCloses(running, stop, os.Stdin)

	err := os.WriteFile("first", nil, 0o600)
	if err != nil {
		return
	}

	<-running.Done()

	_ = os.WriteFile("stopped", nil, 0o600) //nolint:errcheck // the test looks

	_, _ = os.Stdout.WriteString(`{"stopped":true}`) //nolint:errcheck // the parent reads it
}

// deafWrite stands in for an rtly that hangs where nothing reaches it.
func deafWrite() {
	err := os.WriteFile("first", nil, 0o600)
	if err == nil {
		time.Sleep(time.Hour)
	}
}

//nolint:paralleltest // t.Setenv
func TestAWriteThatHangsDoesNotKeepTheServerAlive(t *testing.T) {
	soon := func(server *lsp.Server) {
		lsp.Commands(server)
		lsp.SetLeaving(server, time.Second, 2*time.Second)
	}

	for _, kind := range []string{hangs, deaf} {
		for _, how := range []string{shutDown, hungUp} {
			t.Setenv(fakeEnv, kind)

			session := start(t, soon)
			session.initialize(map[string]any{})

			dir := project(t)
			session.ask(
				executeCommand,
				command(lsp.CommandAdd, map[string]any{folderKey: uriOf(dir)}),
			)
			appears(t, filepath.Join(dir, "first"))

			if how == shutDown {
				closing := session.ask("shutdown", nil)

				session.reply()

				if got := session.reply(); got["id"] != float64(closing) {
					t.Errorf("%s: %v", kind, got)
				}
			}

			_ = session.in.Close() //nolint:errcheck // a pipe

			err := session.end()
			if err != nil {
				t.Errorf("%s, %s: %v", kind, how, err)
			}

			_, err = os.Stat(filepath.Join(dir, "stopped"))
			if kind == hangs && err != nil {
				t.Errorf("%s: it was not told to stop: %v", how, err)
			}
		}
	}
}

func frames(bodies ...string) string {
	var all strings.Builder

	for _, body := range bodies {
		fmt.Fprintf(&all, "Content-Length: %d\r\n\r\n%s", len(body), body)
	}

	return all.String()
}

func TestAnEditorThatStopsReadingDoesNotKeepTheServerAlive(t *testing.T) {
	t.Parallel()

	input := frames(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"test/unknown"}`,
		`{"jsonrpc":"2.0","id":3,"method":"shutdown"}`,
	)
	unread, output := io.Pipe()

	defer func() { _ = unread.Close() }() //nolint:errcheck // a pipe

	ended := make(chan error, 1)
	server := lsp.New("dev", lsp.Child{Program: ""}, func(dir string) string { return dir })

	go func() { ended <- server.Serve(t.Context(), strings.NewReader(input), output) }()

	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(patient):
		t.Fatal("the session did not end")
	}
}

func TestTwoRequestsWithOneIDBothEnd(t *testing.T) {
	t.Parallel()

	started := make(chan struct{}, 2)
	session := start(t, func(server *lsp.Server) {
		server.Requests["test/wait"] = func(ctx context.Context, _ json.RawMessage) (any, error) {
			started <- struct{}{}

			<-ctx.Done()

			return nil, ctx.Err()
		}
	})
	session.initialize(map[string]any{})

	for range 2 {
		session.send(map[string]any{"id": 77, methodField: "test/wait"})
		<-started
	}

	closing := session.ask("shutdown", nil)

	for _, want := range []int{77, 77, closing} {
		if got := session.reply(); got["id"] != float64(want) {
			t.Errorf("want the answer to %d, got %v", want, got)
		}
	}
}

func TestARequestKeepsTheTextItStartedWith(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	changed := make(chan struct{}, 1)
	session := start(t, func(server *lsp.Server) {
		server.Listeners = append(server.Listeners, func(method, _ string) {
			if method == "textDocument/didChange" {
				changed <- struct{}{}
			}
		})
		server.Requests["test/text"] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			<-release

			var uri string

			if json.Unmarshal(raw, &uri) != nil {
				return nil, &lsp.Error{Code: -32602, Message: "a URI"}
			}

			doc, _ := server.Document(ctx, uri)

			return doc.Text, nil
		}
	})
	session.initialize(map[string]any{})

	uri := uriOf(filepath.Join(t.TempDir(), manifestFile))
	session.notify("textDocument/didOpen", open(uri, "old"))

	asked := session.ask("test/text", uri)
	session.notify("textDocument/didChange", map[string]any{
		textDocument: map[string]any{
			uriKey: uri,
		},
		changes: []any{map[string]any{textField: "new"}},
	})
	<-changed
	close(release)

	if got := session.reply(); got["id"] != float64(asked) || got["result"] != "old" {
		t.Errorf("got %v", got)
	}
}

func TestASettingOfTheWrongTypeIsLoggedAndTheDefaultUsed(t *testing.T) {
	t.Setenv(fakeEnv, "say")
	t.Setenv(agent.OfflineEnv, "")

	logged := func(session *editor) {
		t.Helper()

		got := session.next()
		if got[methodField] != "window/logMessage" ||
			!strings.Contains(fmt.Sprint(got), "wrong type") {
			t.Errorf("got %v", got)
		}
	}

	for _, given := range []any{map[string]any{offline: "false"}, []any{}, "offline"} {
		session := start(t, runs)

		answer, code := session.call("initialize", map[string]any{initOptions: given})
		if code != 0 {
			t.Fatalf("%v: %v", given, answer)
		}

		logged(session)

		folder := uriOf(project(t))
		if got := session.audit(folder); got.Offline != "" {
			t.Errorf("%v: %+v", given, got)
		}

		changed := func(value any) {
			session.notify("workspace/didChangeConfiguration", map[string]any{
				"settings": map[string]any{lsp.SettingsSection: value},
			})
		}

		changed(map[string]any{offline: true})
		changed(map[string]any{offline: 1})
		logged(session)

		if got := session.audit(folder); got.Offline != "" {
			t.Errorf("%v: not the default: %+v", given, got)
		}
	}
}

func TestAChildThatSaysTooMuchAboutItsFailureIsCut(t *testing.T) {
	t.Setenv(fakeEnv, "shout")

	session := start(t, runs)
	session.initialize(map[string]any{})

	answer, code := session.call("test/audit", inFolder(uriOf(project(t))))
	if said := fmt.Sprint(answer); code != -32603 || len(said) > 80<<10 ||
		!strings.Contains(said, "the end") {
		t.Errorf("%d, %d bytes", code, len(said))
	}
}

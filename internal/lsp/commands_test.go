package lsp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/lsp"
	"github.com/rattlery/rtly/internal/projlock"
)

const (
	executeCommand = "workspace/executeCommand"
	lockFile       = ".rtly/project.lock"
	hungUp         = "hang up"
)

// slowWrite stands in for rtly between its write of rtly.lock and its write of rtly.toml.
func slowWrite() {
	err := os.WriteFile("first", nil, 0o600)

	time.Sleep(time.Second)

	if err == nil {
		err = os.WriteFile("second", nil, 0o600)
	}

	if err != nil {
		return
	}

	_, _ = os.Stdout.WriteString(`{"done":true}`) //nolint:errcheck // the parent reads it
}

// standIn is an rtly that fails after it began to write, waits for another one, hangs, or says too
// much.
func standIn(kind string) {
	switch kind {
	case anttKind:
		fakeAntt()
	case hangs:
		hangingWrite()
	case deaf:
		deafWrite()
	case shouts:
		_, _ = fmt.Fprint(os.Stderr, strings.Repeat("x", 100<<20), "the end")

		os.Exit(1) //nolint:revive // stands in for rtly's main
	case "network":
		_, _ = fmt.Fprint(os.Stderr, "first line\nrtly: audit needs the network: run it without "+
			"--offline and RTLY_OFFLINE\n")

		os.Exit(4) //nolint:revive // stands in for rtly's main
	case "half":
		err := os.WriteFile("first", nil, 0o600)

		time.Sleep(time.Second)

		_, _ = fmt.Fprintln(os.Stderr, "rtly: broke after writing", err)

		os.Exit(1) //nolint:revive // stands in for rtly's main
	case "lock":
		lockedWrite()
	default:
		reply := `"` + strings.Repeat("x", 17<<20) + `"`
		_, _ = os.Stdout.WriteString(reply) //nolint:errcheck // the parent reads it
	}
}

// lockedWrite waits for another rtly before it writes.
func lockedWrite() {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()

	waiting, _ := lsp.UntilStdinCloses(ctx, stop, os.Stdin)

	release, err := projlock.Take(waiting, lockFile, "rtly add", func(string) {})

	switch {
	case waiting.Err() != nil:
		answer := fmt.Sprintf(`{"error":{"message":%q}}`, lsp.ErrStoppedWaiting)
		_, _ = os.Stdout.WriteString(answer) //nolint:errcheck // the parent reads it
	case err == nil:
		defer release()

		_ = os.WriteFile("wrote", nil, 0o600) //nolint:errcheck // the test looks

		_, _ = os.Stdout.WriteString(`{"done":true}`) //nolint:errcheck // the parent reads it
	default:
	}
}

func command(name string, args map[string]any) map[string]any {
	return map[string]any{"command": name, "arguments": []any{args}}
}

func appears(t *testing.T, path string) {
	t.Helper()

	for deadline := time.Now().Add(patient); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		_, err := os.Stat(path)
		if err == nil {
			return
		}
	}

	t.Fatal("never written:", path)
}

func TestEveryCommandRunsItsRtlyLine(t *testing.T) {
	t.Setenv(fakeEnv, "say")

	session := start(t, lsp.Commands)
	answer := session.initialize(map[string]any{})

	capabilities, found := answer[abilities].(map[string]any)
	if !found {
		t.Fatal(answer)
	}

	provider, found := capabilities["executeCommandProvider"].(map[string]any)
	if !found {
		t.Fatal(capabilities)
	}

	dir := project(t)
	full := map[string]any{
		folderKey: uriOf(filepath.Join(dir, "src")), queryKey: "two words", "limit": 3,
		packagesKey: []string{"a/b", "c/d"}, "dev": true, "latest": true,
	}
	lines := map[string]string{
		lsp.CommandSearch:          "search|--json|--limit|3|--|two words",
		lsp.CommandSearchContracts: "search|--json|--functions|--limit|3|--|two words",
		lsp.CommandAdd:             "add|--json|a/b|c/d|--dev",
		lsp.CommandRemove:          "remove|--json|a/b|c/d",
		lsp.CommandUpdate:          "update|--json|a/b|c/d|--latest",
		lsp.CommandAudit:           "audit|--json",
		lsp.CommandFetch:           "fetch|--json",
		lsp.CommandVerify:          "verify|--json",
	}

	if offered := fmt.Sprint(provider["commands"]); len(strings.Fields(offered)) != len(lines) {
		t.Error("offered", offered)
	}

	for name, want := range lines {
		if !slices.Contains(toStrings(provider["commands"]), name) {
			t.Error("not offered:", name)
		}

		got := session.ran(command(name, full))
		if got.Dir != dir || strings.Join(got.Args, "|") != want {
			t.Errorf("%s: ran %+v", name, got)
		}
	}

	full["dryRun"] = true
	if got := session.ran(command(lsp.CommandAdd, full)); !slices.Contains(got.Args, "--dry-run") {
		t.Errorf("dry run: %+v", got)
	}
}

func toStrings(value any) []string {
	list, ok := value.([]any)
	if !ok {
		return nil
	}

	out := make([]string, 0, len(list))

	for _, one := range list {
		out = append(out, fmt.Sprint(one))
	}

	return out
}

func (e *editor) ran(params map[string]any) ran {
	e.t.Helper()

	answer, code := e.call(executeCommand, params)
	if code != 0 {
		e.t.Fatalf("%v: %v", params, answer)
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

func TestABadCommandIsRefused(t *testing.T) {
	t.Parallel()

	session := start(t, lsp.Commands)
	session.initialize(map[string]any{})

	folder := uriOf(project(t))

	for _, params := range []map[string]any{
		command("rattlery.server.nothing", map[string]any{folderKey: folder}),
		command(lsp.CommandAudit, map[string]any{folderKey: "untitled:one"}),
		command(lsp.CommandRemove, map[string]any{folderKey: folder, packagesKey: []string{"--force"}}),
		{"command": lsp.CommandAudit},
	} {
		answer, code := session.call(executeCommand, params)
		if code != -32602 {
			t.Errorf("%v: %v", params, answer)
		}
	}
}

func TestACancelledWriteStillFinishes(t *testing.T) {
	t.Setenv(fakeEnv, "slow")

	for _, name := range []string{
		lsp.CommandAdd, lsp.CommandUpdate, lsp.CommandRemove, lsp.CommandFetch,
	} {
		for _, how := range []string{cancelled, shutDown, hungUp} {
			session := start(t, lsp.Commands)
			session.initialize(map[string]any{})

			dir := project(t)
			asked := session.ask(
				executeCommand,
				command(name, map[string]any{folderKey: uriOf(dir)}),
			)

			appears(t, filepath.Join(dir, "first"))

			switch how {
			case cancelled:
				session.notify("$/cancelRequest", map[string]any{"id": asked})
			case shutDown:
				session.ask("shutdown", nil)
			default:
				_ = session.in.Close() //nolint:errcheck // a pipe

				err := session.end()
				if err != nil {
					t.Errorf("hang up: %v", err)
				}
			}

			// The reply to the command still says what rtly did.
			if got := session.reply(); got["error"] != nil || got["result"] == nil {
				t.Errorf("%s, %s: %v", name, how, got)
			}

			_, err := os.Stat(filepath.Join(dir, "second"))
			if err != nil {
				t.Errorf("%s, %s: the write was cut short: %v", name, how, err)
			}
		}
	}
}

func TestACancelledReadEndsItsChild(t *testing.T) {
	t.Setenv(fakeEnv, "sleep")

	session := start(t, lsp.Commands)
	session.initialize(map[string]any{})

	folder := uriOf(project(t))

	for _, params := range []map[string]any{
		command(lsp.CommandAudit, map[string]any{folderKey: folder}),
		command(lsp.CommandAdd, map[string]any{folderKey: folder, "dryRun": true}),
	} {
		id := session.ask(executeCommand, params)
		session.notify("$/cancelRequest", map[string]any{"id": id})

		failure, ok := session.reply()["error"].(map[string]any)
		if !ok || failure["code"] != float64(-32800) {
			t.Errorf("%v: %v", params, failure)
		}
	}
}

// wantFailed looks at the code and the message of an answer that has an error.
func wantFailed(t *testing.T, answer map[string]any, want errorCode, holds string) {
	t.Helper()

	failure, found := answer["error"].(map[string]any)
	if !found {
		t.Fatalf("no error: %.200v", answer)
	}

	message := fmt.Sprint(failure["message"])
	if failure["code"] != float64(want) || !strings.Contains(message, holds) {
		t.Errorf("want %d %q, got %v %.200s", want, holds, failure["code"], message)
	}
}

func TestAWriteWaitingForAnotherRtlyCanBeGivenUp(t *testing.T) {
	t.Setenv(fakeEnv, "lock")

	for _, how := range []string{cancelled, shutDown, hungUp} {
		dir := project(t)

		err := os.Mkdir(filepath.Join(dir, ".rtly"), 0o700)
		if err != nil {
			t.Fatal(err)
		}

		release, err := projlock.Take(
			t.Context(), filepath.Join(dir, lockFile), "rtly add", func(string) {},
		)
		if err != nil {
			t.Fatal(err)
		}

		session := start(t, lsp.Commands)
		session.initialize(map[string]any{})

		asked := session.ask(
			executeCommand,
			command(lsp.CommandAdd, map[string]any{folderKey: uriOf(dir)}),
		)

		time.Sleep(time.Second)

		switch how {
		case cancelled:
			session.notify("$/cancelRequest", map[string]any{"id": asked})
		case shutDown:
			session.ask("shutdown", nil)
		default:
			_ = session.in.Close() //nolint:errcheck // a pipe

			err = session.end()
			if err != nil {
				t.Errorf("hang up: %v", err)
			}
		}

		wantFailed(t, session.reply(), -32800, "cancelled")

		_, err = os.Stat(filepath.Join(dir, "wrote"))
		if err == nil {
			t.Errorf("%s: it wrote all the same", how)
		}

		release()
	}
}

func TestShutdownLeavesTheEditorServedWhileAWriteFinishes(t *testing.T) {
	t.Setenv(fakeEnv, "slow")

	session := start(t, lsp.Commands)
	session.initialize(map[string]any{})

	dir := project(t)
	wrote := session.ask(
		executeCommand,
		command(lsp.CommandAdd, map[string]any{folderKey: uriOf(dir)}),
	)

	appears(t, filepath.Join(dir, "first"))

	closing := session.ask("shutdown", nil)
	other := session.ask("test/other", nil)

	for _, want := range []int{other, wrote, closing} {
		if got := session.reply(); got["id"] != float64(want) {
			t.Errorf("want the answer to %d, got %v", want, got)
		}
	}
}

func TestACancelledWriteThatFailsSaysWhy(t *testing.T) {
	t.Setenv(fakeEnv, "half")

	session := start(t, lsp.Commands)
	session.initialize(map[string]any{})

	dir := project(t)
	asked := session.ask(
		executeCommand,
		command(lsp.CommandAdd, map[string]any{folderKey: uriOf(dir)}),
	)

	appears(t, filepath.Join(dir, "first"))
	session.notify("$/cancelRequest", map[string]any{"id": asked})

	wantFailed(t, session.reply(), -32603, "broke after writing")
}

func TestOnlyFoldersOpenInTheEditorAreRunIn(t *testing.T) {
	t.Setenv(fakeEnv, "say")

	first, second := project(t), project(t)
	named := func(dir string) []any { return []any{map[string]any{uriKey: uriOf(dir)}} }
	refused := func(session *editor, dir string) bool {
		answer, code := session.call(
			executeCommand,
			command(lsp.CommandAdd, map[string]any{folderKey: uriOf(dir)}),
		)

		return code == -32602 && strings.Contains(fmt.Sprint(answer), "outside the folders open")
	}

	for _, opened := range []map[string]any{
		{"workspaceFolders": named(first)},
		{rootKey: uriOf(first)},
	} {
		session := start(t, lsp.Commands)
		session.initialize(opened)

		if !refused(session, second) || !refused(session, filepath.Dir(first)) {
			t.Errorf("%v: ran outside", opened)
		}

		session.ran(
			command(lsp.CommandAdd, map[string]any{folderKey: uriOf(filepath.Join(first, "src"))}),
		)
		session.notify("workspace/didChangeWorkspaceFolders", map[string]any{
			"event": map[string]any{"added": named(second), "removed": named(first)},
		})
		session.ran(command(lsp.CommandAdd, map[string]any{folderKey: uriOf(second)}))

		if !refused(session, first) {
			t.Errorf("%v: ran in a folder that was closed", opened)
		}
	}
}

func TestAnAnswerTooLongIsNotPassedOn(t *testing.T) {
	t.Setenv(fakeEnv, "flood")

	session := start(t, lsp.Commands)
	session.initialize(map[string]any{})

	folder := uriOf(project(t))

	for _, name := range []string{lsp.CommandAudit, lsp.CommandAdd} {
		answer, _ := session.call(executeCommand, command(name, map[string]any{folderKey: folder}))
		wantFailed(t, answer, -32603, "16 MiB")
	}
}

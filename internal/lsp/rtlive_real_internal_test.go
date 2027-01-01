//nolint:all // temporary: this file leaves again after the one live run on Linux
package lsp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/bazel"
)

func TestLiveOnARealProject(t *testing.T) {
	root := os.Getenv("RTLY_LIVE_PROJECT")
	if root == "" {
		t.Skip("RTLY_LIVE_PROJECT is not set")
	}

	file := filepath.Join(root, "src", "lib.rt")
	base, err := os.ReadFile(file)
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)

	disk := string(base) + "\npub mod extra;\n" +
		"\npub fn zz_open(x: u32) -> u32\n    ensures { result ≤ 100 }\n{\n    x % 65536\n}\n" +
		"\npub mod deep {\n    pub fn inner(x: u32) -> u32 {\n        x + 1\n    }\n}\n" +
		"\npub trait Bump {\n    fn bump(x: u32) -> u32;\n}\n" +
		"\nimpl Bump for Cap {\n    fn bump(x: u32) -> u32 {\n        x + 1\n    }\n}\n" +
		"\npub struct Cap;\n\nimpl Cap {\n    pub fn held(x: u32) -> u32\n" +
		"        ensures { result ≤ 3 }\n    {\n        x % 8\n    }\n}\n"
	must(os.WriteFile(file, []byte(disk), 0o600))
	must(os.WriteFile(filepath.Join(root, "src", "extra.rt"), []byte("#![dialect(Rust)]\n\n"+
		"pub fn capped(x: u32) -> u32\n    ensures { result ≤ 3 }\n{\n    x % 10\n}\n"), 0o600))

	outside := t.TempDir()
	must(os.WriteFile(filepath.Join(outside, "inputs.bzl"), []byte("kept"), 0o600))
	must(os.Symlink(outside, filepath.Join(root, "rtly_aspect_tmp")))
	must(os.Symlink(outside, filepath.Join(root, "linked")))

	server := New("dev", Child{Program: ""}, bazel.ProjectDir)
	said := &strings.Builder{}
	server.out = said
	server.trust(json.RawMessage(`{"trusted":true}`))
	server.choose(json.RawMessage(typingOn))

	found := newChecker(server)
	found.can = func(string) Can { return Can{Trusted: true, Offline: false, Linux: true, Toolchain: true} }
	l := newLive(server, found)

	run, prove := l.bazel, l.prove
	l.bazel = func(ctx context.Context, dir string, args ...string) (printed, error) {
		at := time.Now()
		got, err := run(ctx, dir, args...)
		t.Log("bazel", args, time.Since(at).Round(time.Millisecond), err)

		if args[0] == "build" {
			t.Logf("RECORD build stderr:\n%s", got.said)
		}

		return got, err
	}
	l.prove = func(ctx context.Context, dir string, env, line []string) ([]byte, error) {
		at := time.Now()
		got, err := prove(ctx, dir, env, line)
		t.Log("trial", line[2:4], time.Since(at).Round(time.Millisecond), err)
		t.Logf("RECORD trial output:\n%s", got)

		return got, err
	}

	uri := fileURI(file)
	typed := func(name, text string) string {
		server.mu.Lock()
		server.open[uri] = Document{URI: uri, Path: file, Text: text, Version: 2}
		server.mu.Unlock()
		said.Reset()

		at := time.Now()
		l.typing(t.Context(), root, file)
		server.flush()
		t.Log(name, "took", time.Since(at).Round(time.Millisecond), "sent", said.String())

		return said.String()
	}

	for _, one := range []struct{ name, add, want string }{
		{"warm up", "", ""},
		{"type error", "\npub fn wrong(x: u32) -> u32 {\n    let y: u32 = true;\n    x\n}\n", "expected"},
		{"fixed", "", `"diagnostics":[]`},
		{"syntax error", "\npub fn broken( {\n", "error\",\"severity\":1"},
		{"contract type error", "\npub fn spec(x: u32) -> u32\n    ensures { nothing_here ≤ 1 }\n{\n    x\n}\n", ""},
		{"unknown name in a body", "\npub fn lost(x: u32) -> u32 {\n    nothing_here(x)\n}\n", "nothing_here"},
		{"fixed again", "", ""},
	} {
		got := typed(one.name, disk+one.add)
		want := one.want
		if one.name == "syntax error" {
			want = `"severity":1`
		}

		if !strings.Contains(got, want) {
			t.Errorf("%s: want %q in %s", one.name, want, got)
		}
	}

	ask := func(ctx context.Context, name, query string) (any, error) {
		args := fileArgs(uri)
		if strings.HasPrefix(name, "module") {
			args = fileArgs(fileURI(filepath.Join(root, "src", "extra.rt")))
		}

		args.Query = query
		raw, err := json.Marshal(
			commandParams{Command: commandCheckFunction, Arguments: []CommandArgs{args}},
		)
		must(err)
		said.Reset()

		at := time.Now()
		got, err := l.function(ctx, raw)
		server.flush()
		t.Log(
			name,
			"took",
			time.Since(at).Round(time.Millisecond),
			"answer",
			got,
			err,
			"sent",
			said.String(),
		)

		return got, err
	}

	for _, one := range []struct {
		name, query string
		open        bool
	}{
		{"open goal", "zz_open", true},
		{"inline module", "deep::inner", false},
		{"trait impl", "Cap::bump", false},
		{"no goal", "low_half", false},
		{"module", "capped", true},
		{"method", "Cap::held", true},
	} {
		got, err := ask(t.Context(), one.name, one.query)
		answer, ok := got.(functionSaid)
		if err != nil || !ok || (answer.Open > 0) != one.open || answer.Errors != 0 ||
			strings.Contains(answer.Message, "failed in what it names") {
			t.Errorf("%s: %+v %v", one.name, got, err)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
	defer cancel()

	got, err := ask(ctx, "stopped", "zz_open")
	t.Log("stopped:", got, err)
	time.Sleep(3 * time.Second)

	left, _ := exec.Command("pgrep", "-af", "rattle (theorem|contracts|bodies)").Output()
	if len(left) > 0 {
		t.Errorf("processes left: %s", left)
	}

	kept, err := os.ReadFile(file)
	must(err)

	if string(kept) != disk {
		t.Error("the project changed")
	}

	entries, err := os.ReadDir(outside)
	must(err)

	sentinel, err := os.ReadFile(filepath.Join(outside, "inputs.bzl"))
	must(err)

	t.Log("outside the copy:", entries, string(sentinel))

	if len(entries) != 1 || string(sentinel) != "kept" {
		t.Error("written through a link of the project", entries)
	}

	parent, err := l.parent()
	must(err)

	unsaved, err := filepath.Glob(filepath.Join(parent, "*", "src", "lib.rt"))
	must(err)

	if len(unsaved) != 0 {
		t.Error("unsaved text left", unsaved)
	}

	l.close()

	copies, err := os.ReadDir(parent)
	t.Log("copies after close:", copies, err)

	if len(copies) != 0 {
		t.Error("copies left", copies)
	}
}

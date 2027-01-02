package lsp

import (
	"io"
	"os"
	"slices"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
)

func TestAnEditorClientCanNeverCountAsAPersonTold(t *testing.T) {
	t.Parallel()

	//nolint:exhaustruct_v5 // nothing is started
	server := New("dev", Child{Program: ""}, bazel.ProjectDir)
	connect := server.guarded(func(string) (*fetch.Client, error) {
		//nolint:exhaustruct_v5 // only the writers matter
		return &fetch.Client{Warnings: os.Stderr}, nil
	})

	client, err := connect("")
	if err != nil || client.Warnings != io.Discard {
		t.Fatalf("warnings go to %v, %v", client, err)
	}
}

func TestAnRtlyThatTheEditorStartsTellsNoPerson(t *testing.T) {
	//nolint:exhaustruct_v5 // nothing is started
	run := Child{Program: "rtly"}.command(t.Context(), "", []string{"add"})
	if !slices.Contains(run.cmd.Env, relayedEnv+"=1") {
		t.Fatalf("the child gets %v", run.cmd.Env)
	}

	t.Setenv(relayedEnv, "1")

	if !fetch.IsRelayed(Relaying(t.Context())) {
		t.Error("the child's run counts as read by a person")
	}
}

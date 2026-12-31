package lsp_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/lsp"
)

type listedTest struct {
	Target string `json:"target"`
}

type listed struct {
	Tests []listedTest `json:"tests"`
}

func TestTheTestListFollowsTheBuildFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	build := filepath.Join(root, "BUILD.bazel")
	write := func(text string) {
		err := os.WriteFile(build, []byte(text), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}
	write("rattle_test(name = \"one\")\n")

	editor := startIn(t, func(string) string { return root }, (*lsp.Server).ServeFeatures)
	editor.initialize(map[string]any{})

	targets := func() []string {
		var reply listed

		// A second "view changed" may still be on its way, so this waits for the answer itself.
		answer := editor.answer("rattlery/tests", map[string]any{uriKey: uriOf(root)})

		err := json.Unmarshal([]byte(answer), &reply)
		if err != nil {
			t.Fatal(err)
		}

		out := make([]string, 0, len(reply.Tests))
		for _, one := range reply.Tests {
			out = append(out, one.Target)
		}

		return out
	}

	if got := targets(); len(got) != 1 || got[0] != "//:one" {
		t.Fatalf("got %v", got)
	}

	write("rattle_test(name = \"two\")\n")
	editor.notify("workspace/didChangeWatchedFiles", map[string]any{
		"changes": []any{map[string]any{"uri": uriOf(build), "type": 2}},
	})
	editor.until("rattlery/viewChanged")

	if got := targets(); len(got) != 1 || got[0] != "//:two" {
		t.Errorf("got %v", got)
	}
}

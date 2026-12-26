package assistants

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVSCodeAloneLeavesNoCopilotCLI(t *testing.T) {
	t.Parallel()

	home := tempHome(t)
	put(t, filepath.Join(home.Config, "Code", "x"), "")

	vscode, copilot := agent(t, "vscode"), agent(t, "copilot")

	done := vscode.Add(context.Background(), home, false)
	if done.Action != Added || copilot.Found(home) {
		t.Fatal(done.Action, done.Err, copilot.Found(home))
	}

	done = vscode.Remove(context.Background(), home, false, []string{"vscode"})

	_, err := os.Stat(filepath.Join(home.Dir, ".copilot"))
	if done.Action != Removed || !os.IsNotExist(err) {
		t.Error(done.Action, done.Err, err)
	}
}

func TestVSCodeKeepsTheFileOfCopilotCLI(t *testing.T) {
	t.Parallel()

	home := tempHome(t)
	put(t, filepath.Join(home.Config, "Code", "x"), "")
	put(t, filepath.Join(home.Dir, ".copilot", "config.json"), "{}")

	vscode := agent(t, "vscode")
	vscode.Add(context.Background(), home, false)
	vscode.Remove(context.Background(), home, false, []string{"vscode"})

	if !agent(t, "copilot").Found(home) {
		t.Error("Copilot CLI is here")
	}

	_, err := os.Stat(vscode.File(home))
	if err != nil {
		t.Error(err)
	}
}

func TestAMissingCommandIsSaidInPlainWords(t *testing.T) {
	t.Parallel()

	home := tempHome(t)
	put(t, filepath.Join(home.Dir, ".claude", "x"), "")

	done := agent(t, "claude-code").Add(context.Background(), home, false)
	if done.Err == nil || !strings.HasSuffix(done.Err.Error(), "run this again") {
		t.Error(done.Err)
	}
}

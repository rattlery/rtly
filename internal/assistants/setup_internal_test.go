package assistants

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	idCursor = "cursor"
	idCodex  = "codex"
)

func tempHome(t *testing.T) *Home {
	t.Helper()

	dir := t.TempDir()
	program := filepath.Join(dir, "bin", "rtly")
	put(t, program, "")

	return &Home{
		Getenv:   func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", exec.ErrNotFound },
		Run:      func(context.Context, string, ...string) ([]byte, error) { return nil, exec.ErrNotFound },
		Dir:      dir,
		Config:   filepath.Join(dir, "config"),
		GOOS:     "linux",
		Program:  program,
	}
}

func put(t *testing.T, path, text string) {
	t.Helper()

	err := os.MkdirAll(filepath.Dir(path), 0o700)
	if err == nil {
		err = os.WriteFile(path, []byte(text), 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}
}

func got(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path) //nolint:gosec // a file of this test
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func agent(t *testing.T, id string) *Agent {
	t.Helper()

	for _, one := range Agents() {
		if one.ID == id {
			return one
		}
	}

	t.Fatal("no agent " + id)

	return nil
}

// install leaves the folder of an agent that its file alone does not show.
func install(t *testing.T, a *Agent, h *Home) {
	t.Helper()

	if a.shared {
		put(t, filepath.Join(a.found(h)[0], "x"), "")
	}
}

func addAndRemove(t *testing.T, a *Agent, h *Home, before string) {
	t.Helper()

	ctx := context.Background()

	put(t, a.File(h), before)
	install(t, a, h)

	if done := a.Add(ctx, h, true); done.Action != Added || got(t, a.File(h)) != before {
		t.Fatalf("%s: dry run: %+v", a.ID, done)
	}

	if done := a.Add(ctx, h, false); done.Action != Added || !a.SetUp(h) {
		t.Fatalf("%s: add: %+v\n%s", a.ID, done, got(t, a.File(h)))
	}

	after := got(t, a.File(h))
	if done := a.Add(ctx, h, false); done.Action != Already || got(t, a.File(h)) != after {
		t.Fatalf("%s: second add: %+v", a.ID, done)
	}

	if done := a.Remove(ctx, h, false, nil); done.Action != Removed || got(t, a.File(h)) != before {
		t.Fatalf("%s: remove: %+v\nfrom:\n%s\nto:\n%q", a.ID, done, after, got(t, a.File(h)))
	}
}

func TestEveryAgentKeepsWhatItsConfigHeld(t *testing.T) {
	t.Parallel()

	held := map[language]string{
		langJSON: "{\n  // mine\n  \"theme\": \"dark\" // too\n}\n",
		langTOML: "# mine\nmodel = \"x\"\n",
		langYAML: "# mine\nmodel: x\n",
	}

	for _, a := range Agents() {
		if a.cli != "" {
			continue
		}

		// The first round may leave an empty list behind, the second must change nothing.
		h := tempHome(t)
		put(t, a.File(h), held[a.format.lang])
		install(t, a, h)
		a.Add(context.Background(), h, false)
		a.Remove(context.Background(), h, false, nil)

		kept := got(t, a.File(h))
		if !strings.Contains(kept, "mine") || strings.Contains(kept, "rtly") {
			t.Errorf("%s: %q", a.ID, kept)
		}

		addAndRemove(t, a, h, kept)
	}
}

func TestOtherServersStay(t *testing.T) {
	t.Parallel()

	cases := map[string][]string{
		idCursor: {
			"{\n  \"mcpServers\": {\n    \"other\": {\"command\": \"o\"}, // keep\n  },\n}\n",
			"\xef\xbb\xbf{\r\n  \"mcpServers\": {\r\n    \"other\": {\"command\": \"o\"}\r\n  }\r\n}\r\n",
		},
		idCodex: {"[mcp_servers.other]\ncommand = \"o\"\n"},
		"vibe":  {"[[mcp_servers]]\nname = \"other\"\ncommand = \"o\"\n"},
		"goose": {"extensions:\n  other:\n    cmd: o\n# end\n"},
		"continue": {
			"mcpServers:\n  - name: other\n    command: o\nrules: []\n",
			"mcpServers:\n- name: other\n  command: o\n",
		},
	}

	for id, texts := range cases {
		for _, text := range texts {
			addAndRemove(t, agent(t, id), tempHome(t), text)
		}
	}
}

func TestAConfigThatDoesNotParseIsLeftAlone(t *testing.T) {
	t.Parallel()

	for _, id := range []string{idCursor, idCodex, "goose"} {
		h, a := tempHome(t), agent(t, id)
		put(t, a.File(h), "{ [ broken")

		done := a.Add(context.Background(), h, false)
		if done.Action != Failed || !strings.Contains(done.Snippet, "rtly") ||
			got(t, a.File(h)) != "{ [ broken" {
			t.Errorf("%s: %+v", id, done)
		}

		_, err := os.Stat(sharedSkill(h))
		if err == nil {
			t.Errorf("%s: the skill was written", id)
		}
	}
}

func TestOnlyAnEntryOfRtlyIsChanged(t *testing.T) {
	t.Parallel()

	ctx, h, a := context.Background(), tempHome(t), agent(t, idCursor)
	other := `{"mcpServers":{"rtly":{"command":"something","args":["mcp"]}}}`
	put(t, a.File(h), other)

	if done := a.Add(ctx, h, false); done.Action != Kept || got(t, a.File(h)) != other {
		t.Errorf("add: %+v", done)
	}

	if done := a.Remove(ctx, h, false, nil); done.Action != Kept || got(t, a.File(h)) != other {
		t.Errorf("remove: %+v", done)
	}

	gone := scalar(filepath.Join(h.Dir, "gone", "rtly"))
	put(t, a.File(h), `{"mcpServers":{"rtly":{"command":`+gone+`,"args":["mcp"],"env":{"A":"1"}}}}`)

	done := a.Add(ctx, h, false)
	text := got(t, a.File(h))

	if done.Action != Updated || !strings.Contains(text, scalar(h.Program)) ||
		!strings.Contains(text, `"A":"1"`) {
		t.Errorf("stale: %+v\n%s", done, text)
	}
}

func TestClaudeCodeIsSetUpThroughItsOwnCommand(t *testing.T) {
	t.Parallel()

	ctx, h, a := context.Background(), tempHome(t), agent(t, "claude-code")

	put(t, a.File(h), "{}")
	h.Program = filepath.Join(h.Dir, "Program Files", "rtly")
	put(t, h.Program, "")

	done := a.Add(ctx, h, false)
	if done.Action != Failed ||
		!strings.Contains(done.Err.Error(), "open a shell where it works") {
		t.Fatalf("without the command: %+v", done)
	}

	var ran [][]string

	h.LookPath = func(string) (string, error) { return "claude", nil }
	h.Run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		ran = append(ran, args)

		text := "{}"
		if args[1] == "add" {
			text = `{"mcpServers":{"rtly":{"command":` + scalar(h.Program) + `,"args":["mcp"]}}}`
		}

		put(t, a.File(h), text)

		return nil, nil
	}

	added := a.Add(ctx, h, false)
	removed := a.Remove(ctx, h, false, nil)

	if added.Action != Added || removed.Action != Removed || len(ran) != 2 {
		t.Fatalf("add %+v, remove %+v, ran %v", added, removed, ran)
	}

	want := []string{"mcp", "add", "--scope", "user", "rtly", "--", h.Program, "mcp"}
	if !slices.Equal(ran[0], want) {
		t.Errorf("ran %v", ran[0])
	}
}

func TestTheSharedSkillStaysWhileAnAgentUsesIt(t *testing.T) {
	t.Parallel()

	ctx, h := context.Background(), tempHome(t)
	cursor, kiro := agent(t, idCursor), agent(t, "kiro")
	shared := filepath.Join(sharedSkill(h), "SKILL.md")
	own := h.in(".kiro", "skills", "rtly", "references", "commands.md")

	put(t, cursor.File(h), "")
	put(t, kiro.File(h), "")
	cursor.Add(ctx, h, false)
	kiro.Add(ctx, h, false)
	got(t, shared)
	got(t, own)

	kiro.Remove(ctx, h, false, nil)
	got(t, shared)

	_, err := os.Stat(h.in(".kiro", "skills", "rtly"))
	if err == nil {
		t.Error("the copy of kiro stayed")
	}

	cursor.Remove(ctx, h, false, nil)

	_, err = os.Stat(sharedSkill(h))
	if err == nil {
		t.Error("the shared skill stayed")
	}
}

func TestAnAgentThatIsNotThereGetsNoFolder(t *testing.T) {
	t.Parallel()

	h, a := tempHome(t), agent(t, idCursor)

	done := a.Add(context.Background(), h, false)
	_, folder := os.Stat(filepath.Dir(a.File(h)))
	_, skill := os.Stat(sharedSkill(h))

	if done.Action != Failed || folder == nil || skill == nil {
		t.Errorf("%+v", done)
	}
}

func TestAConfigThatChangedMeanwhileIsLeftAlone(t *testing.T) {
	t.Parallel()

	h, a := tempHome(t), agent(t, idCursor)
	put(t, a.File(h), `{"theme":"new"}`)

	err := a.write(context.Background(), h, []byte("{}"), changeAdd, false)
	if !errors.Is(err, errChanged) || got(t, a.File(h)) != `{"theme":"new"}` {
		t.Errorf("%v\n%s", err, got(t, a.File(h)))
	}
}

func TestRepointingKeepsCommentsAndFields(t *testing.T) {
	t.Parallel()

	ctx, h := context.Background(), tempHome(t)
	gone := scalar(filepath.Join(h.Dir, "gone", "rtly"))

	for id, text := range map[string]string{
		idCodex:       "[mcp_servers.rtly]\ncommand = " + gone + " # mine\nargs = [\"mcp\"]\n",
		"claude-code": `{"mcpServers":{"rtly":{"command":` + gone + `,"args":["mcp"],"env":{"A":"# mine"}}}}`,
	} {
		a := agent(t, id)
		put(t, a.File(h), text)

		done := a.Add(ctx, h, false)
		after := got(t, a.File(h))

		if done.Action != Updated || !strings.Contains(after, scalar(h.Program)) ||
			!strings.Contains(after, "# mine") {
			t.Errorf("%s: %+v\n%s", id, done, after)
		}
	}
}

func TestACommentOnTheKeyOfTheServersStays(t *testing.T) {
	t.Parallel()

	addAndRemove(t, agent(t, "hermes"), tempHome(t), "mcp_servers: {} # mine\n")
}

func TestRemoveLeavesAnEmptyServerList(t *testing.T) {
	t.Parallel()

	for id, text := range map[string]string{
		idCursor:   "{\n  \"mcpServers\": {}\n}\n",
		"hermes":   "mcp_servers: {}\n",
		"continue": "mcpServers: []\nrules: []\n",
	} {
		addAndRemove(t, agent(t, id), tempHome(t), text)
	}
}

func TestAConfigThatWouldHideTheSettingsIsNotMade(t *testing.T) {
	t.Parallel()

	h, a := tempHome(t), agent(t, "continue")
	put(t, h.in(".continue", "config.json"), "{}")

	done := a.Add(context.Background(), h, false)

	_, err := os.Stat(a.File(h))
	if done.Action != Failed || done.Snippet == "" || err == nil {
		t.Errorf("%+v", done)
	}
}

func TestALinkedSkillFolderStaysWhileAnotherAgentUsesIt(t *testing.T) {
	t.Parallel()

	ctx, h := context.Background(), tempHome(t)
	cursor, kiro := agent(t, idCursor), agent(t, "kiro")

	put(t, cursor.File(h), "")
	put(t, kiro.File(h), "")
	cursor.Add(ctx, h, false)

	err := os.Symlink(h.in(".agents", "skills"), h.in(".kiro", "skills"))
	if err != nil {
		t.Skip("no links here: " + err.Error())
	}

	kiro.Add(ctx, h, false)
	kiro.Remove(ctx, h, false, nil)
	got(t, filepath.Join(sharedSkill(h), "SKILL.md"))
}

func TestASkillOfTheUsersOwnIsKept(t *testing.T) {
	t.Parallel()

	ctx, h, a := context.Background(), tempHome(t), agent(t, idCursor)
	skill := filepath.Join(sharedSkill(h), "SKILL.md")

	put(t, a.File(h), "")
	put(t, skill, "mine")
	a.Add(ctx, h, false)

	if got(t, skill+".bak") != "mine" {
		t.Error("no copy of the user's skill")
	}

	put(t, skill, "edited")

	done := a.Remove(ctx, h, false, nil)
	if got(t, skill) != "edited" || !slices.Contains(done.Left, skill) {
		t.Errorf("%+v", done)
	}
}

func TestEveryEntryOfRtlyIsRemovedWhereverItIs(t *testing.T) {
	t.Parallel()

	ctx, h, a := context.Background(), tempHome(t), agent(t, "opencode")
	plain := h.in(".config", "opencode", "opencode.json")
	other := h.in(".config", "opencode", "opencode.jsonc")

	put(t, plain, `{"mcp":{"mine":{"type":"local","command":["rtly","mcp"]}}}`)
	put(t, other, `{"mcp":{"servers":{"rtly":{"type":"local","command":["rtly","mcp"]}}}}`)

	if done := a.Add(ctx, h, false); done.Action == Added || done.Action == Failed {
		t.Errorf("add: %+v", done)
	}

	done := a.Remove(ctx, h, false, nil)
	if done.Action != Removed || strings.Contains(got(t, plain), "mine") ||
		strings.Contains(got(t, other), "rtly") {
		t.Errorf("remove: %+v", done)
	}
}

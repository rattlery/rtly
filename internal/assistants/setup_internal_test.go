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

func agent(t *testing.T, agentID string) *Agent {
	t.Helper()

	for _, one := range Agents() {
		if one.ID == agentID {
			return one
		}
	}

	t.Fatal("no agent " + agentID)

	return nil
}

// install leaves the folder of an agent that its file alone does not show.
func install(t *testing.T, tool *Agent, home *Home) {
	t.Helper()

	if tool.shared {
		put(t, filepath.Join(tool.found(home)[0], "x"), "")
	}
}

func addAndRemove(t *testing.T, tool *Agent, home *Home, before string) {
	t.Helper()

	ctx := context.Background()

	put(t, tool.File(home), before)
	install(t, tool, home)

	added := tool.Add(
		ctx,
		home,
		true,
	)
	if added.Action != Added ||
		got(t, tool.File(home)) != before {
		t.Fatalf("%s: dry run: %+v", tool.ID, added)
	}

	if done := tool.Add(ctx, home, false); done.Action != Added || !tool.SetUp(home) {
		t.Fatalf("%s: add: %+v\n%s", tool.ID, done, got(t, tool.File(home)))
	}

	after := got(t, tool.File(home))

	again := tool.Add(
		ctx,
		home,
		false,
	)
	if again.Action != Already ||
		got(t, tool.File(home)) != after {
		t.Fatalf("%s: second add: %+v", tool.ID, again)
	}

	removed := tool.Remove(
		ctx,
		home,
		false,
		nil,
	)
	if removed.Action != Removed ||
		got(t, tool.File(home)) != before {
		t.Fatalf(
			"%s: remove: %+v\nfrom:\n%s\nto:\n%q",
			tool.ID,
			removed,
			after,
			got(t, tool.File(home)),
		)
	}
}

func TestEveryAgentKeepsWhatItsConfigHeld(t *testing.T) {
	t.Parallel()

	held := map[language]string{
		langJSON: "{\n  // mine\n  \"theme\": \"dark\" // too\n}\n",
		langTOML: "# mine\nmodel = \"x\"\n",
		langYAML: "# mine\nmodel: x\n",
	}

	for _, tool := range Agents() {
		if tool.cli != "" {
			continue
		}

		// The first round may leave an empty list behind, the second must change nothing.
		home := tempHome(t)
		put(t, tool.File(home), held[tool.format.lang])
		install(t, tool, home)
		tool.Add(context.Background(), home, false)
		tool.Remove(context.Background(), home, false, nil)

		kept := got(t, tool.File(home))
		if !strings.Contains(kept, "mine") || strings.Contains(kept, "rtly") {
			t.Errorf("%s: %q", tool.ID, kept)
		}

		addAndRemove(t, tool, home, kept)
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

	for agentID, texts := range cases {
		for _, text := range texts {
			addAndRemove(t, agent(t, agentID), tempHome(t), text)
		}
	}
}

func TestAConfigThatDoesNotParseIsLeftAlone(t *testing.T) {
	t.Parallel()

	for _, agentID := range []string{idCursor, idCodex, "goose"} {
		home, tool := tempHome(t), agent(t, agentID)
		put(t, tool.File(home), "{ [ broken")

		done := tool.Add(context.Background(), home, false)
		if done.Action != Failed || !strings.Contains(done.Snippet, "rtly") ||
			got(t, tool.File(home)) != "{ [ broken" {
			t.Errorf("%s: %+v", agentID, done)
		}

		_, err := os.Stat(sharedSkill(home))
		if err == nil {
			t.Errorf("%s: the skill was written", agentID)
		}
	}
}

func TestOnlyAnEntryOfRtlyIsChanged(t *testing.T) {
	t.Parallel()

	ctx, home, tool := context.Background(), tempHome(t), agent(t, idCursor)
	other := `{"mcpServers":{"rtly":{"command":"something","args":["mcp"]}}}`
	put(t, tool.File(home), other)

	if done := tool.Add(ctx, home, false); done.Action != Kept || got(t, tool.File(home)) != other {
		t.Errorf("add: %+v", done)
	}

	kept := tool.Remove(
		ctx,
		home,
		false,
		nil,
	)
	if kept.Action != Kept ||
		got(t, tool.File(home)) != other {
		t.Errorf("remove: %+v", kept)
	}

	gone := scalar(filepath.Join(home.Dir, "gone", "rtly"))
	put(
		t,
		tool.File(home),
		`{"mcpServers":{"rtly":{"command":`+gone+`,"args":["mcp"],"env":{"A":"1"}}}}`,
	)

	done := tool.Add(ctx, home, false)
	text := got(t, tool.File(home))

	if done.Action != Updated || !strings.Contains(text, scalar(home.Program)) ||
		!strings.Contains(text, `"A":"1"`) {
		t.Errorf("stale: %+v\n%s", done, text)
	}
}

func TestClaudeCodeIsSetUpThroughItsOwnCommand(t *testing.T) {
	t.Parallel()

	ctx, home, tool := context.Background(), tempHome(t), agent(t, "claude-code")

	put(t, tool.File(home), "{}")
	home.Program = filepath.Join(home.Dir, "Program Files", "rtly")
	put(t, home.Program, "")

	done := tool.Add(ctx, home, false)
	if done.Action != Failed ||
		!strings.Contains(done.Err.Error(), "open a shell where it works") {
		t.Fatalf("without the command: %+v", done)
	}

	var ran [][]string

	home.LookPath = func(string) (string, error) { return "claude", nil }
	home.Run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		ran = append(ran, args)

		text := "{}"
		if args[1] == "add" {
			text = `{"mcpServers":{"rtly":{"command":` + scalar(home.Program) + `,"args":["mcp"]}}}`
		}

		put(t, tool.File(home), text)

		return nil, nil
	}

	added := tool.Add(ctx, home, false)
	removed := tool.Remove(ctx, home, false, nil)

	if added.Action != Added || removed.Action != Removed || len(ran) != 2 {
		t.Fatalf("add %+v, remove %+v, ran %v", added, removed, ran)
	}

	want := []string{"mcp", "add", "--scope", "user", "rtly", "--", home.Program, "mcp"}
	if !slices.Equal(ran[0], want) {
		t.Errorf("ran %v", ran[0])
	}
}

func TestTheSharedSkillStaysWhileAnAgentUsesIt(t *testing.T) {
	t.Parallel()

	ctx, home := context.Background(), tempHome(t)
	cursor, kiro := agent(t, idCursor), agent(t, "kiro")
	shared := filepath.Join(sharedSkill(home), "SKILL.md")
	own := home.in(".kiro", "skills", "rtly", "references", "commands.md")

	put(t, cursor.File(home), "")
	put(t, kiro.File(home), "")
	cursor.Add(ctx, home, false)
	kiro.Add(ctx, home, false)
	got(t, shared)
	got(t, own)

	kiro.Remove(ctx, home, false, nil)
	got(t, shared)

	_, err := os.Stat(home.in(".kiro", "skills", "rtly"))
	if err == nil {
		t.Error("the copy of kiro stayed")
	}

	cursor.Remove(ctx, home, false, nil)

	_, err = os.Stat(sharedSkill(home))
	if err == nil {
		t.Error("the shared skill stayed")
	}
}

func TestAnAgentThatIsNotThereGetsNoFolder(t *testing.T) {
	t.Parallel()

	home, tool := tempHome(t), agent(t, idCursor)

	done := tool.Add(context.Background(), home, false)
	_, folder := os.Stat(filepath.Dir(tool.File(home)))
	_, skill := os.Stat(sharedSkill(home))

	if done.Action != Failed || folder == nil || skill == nil {
		t.Errorf("%+v", done)
	}
}

func TestAConfigThatChangedMeanwhileIsLeftAlone(t *testing.T) {
	t.Parallel()

	home, tool := tempHome(t), agent(t, idCursor)
	put(t, tool.File(home), `{"theme":"new"}`)

	err := tool.write(context.Background(), home, []byte("{}"), changeAdd, false)
	if !errors.Is(err, errChanged) || got(t, tool.File(home)) != `{"theme":"new"}` {
		t.Errorf("%v\n%s", err, got(t, tool.File(home)))
	}
}

func TestRepointingKeepsCommentsAndFields(t *testing.T) {
	t.Parallel()

	ctx, home := context.Background(), tempHome(t)
	gone := scalar(filepath.Join(home.Dir, "gone", "rtly"))

	for agentID, text := range map[string]string{
		idCodex:       "[mcp_servers.rtly]\ncommand = " + gone + " # mine\nargs = [\"mcp\"]\n",
		"claude-code": `{"mcpServers":{"rtly":{"command":` + gone + `,"args":["mcp"],"env":{"A":"# mine"}}}}`,
	} {
		tool := agent(t, agentID)
		put(t, tool.File(home), text)

		done := tool.Add(ctx, home, false)
		after := got(t, tool.File(home))

		if done.Action != Updated || !strings.Contains(after, scalar(home.Program)) ||
			!strings.Contains(after, "# mine") {
			t.Errorf("%s: %+v\n%s", agentID, done, after)
		}
	}
}

func TestACommentOnTheKeyOfTheServersStays(t *testing.T) {
	t.Parallel()

	addAndRemove(t, agent(t, "hermes"), tempHome(t), "mcp_servers: {} # mine\n")
}

func TestRemoveLeavesAnEmptyServerList(t *testing.T) {
	t.Parallel()

	for agentID, text := range map[string]string{
		idCursor:   "{\n  \"mcpServers\": {}\n}\n",
		"hermes":   "mcp_servers: {}\n",
		"continue": "mcpServers: []\nrules: []\n",
	} {
		addAndRemove(t, agent(t, agentID), tempHome(t), text)
	}
}

func TestAConfigThatWouldHideTheSettingsIsNotMade(t *testing.T) {
	t.Parallel()

	home, tool := tempHome(t), agent(t, "continue")
	put(t, home.in(".continue", "config.json"), "{}")

	done := tool.Add(context.Background(), home, false)

	_, err := os.Stat(tool.File(home))
	if done.Action != Failed || done.Snippet == "" || err == nil {
		t.Errorf("%+v", done)
	}
}

func TestALinkedSkillFolderStaysWhileAnotherAgentUsesIt(t *testing.T) {
	t.Parallel()

	ctx, home := context.Background(), tempHome(t)
	cursor, kiro := agent(t, idCursor), agent(t, "kiro")

	put(t, cursor.File(home), "")
	put(t, kiro.File(home), "")
	cursor.Add(ctx, home, false)

	err := os.Symlink(home.in(".agents", "skills"), home.in(".kiro", "skills"))
	if err != nil {
		t.Skip("no links here: " + err.Error())
	}

	kiro.Add(ctx, home, false)
	kiro.Remove(ctx, home, false, nil)
	got(t, filepath.Join(sharedSkill(home), "SKILL.md"))
}

func TestASkillOfTheUsersOwnIsKept(t *testing.T) {
	t.Parallel()

	ctx, home, tool := context.Background(), tempHome(t), agent(t, idCursor)
	skill := filepath.Join(sharedSkill(home), "SKILL.md")

	put(t, tool.File(home), "")
	put(t, skill, "mine")
	tool.Add(ctx, home, false)

	if got(t, skill+".bak") != "mine" {
		t.Error("no copy of the user's skill")
	}

	put(t, skill, "edited")

	done := tool.Remove(ctx, home, false, nil)
	if got(t, skill) != "edited" || !slices.Contains(done.Left, skill) {
		t.Errorf("%+v", done)
	}
}

func TestEveryEntryOfRtlyIsRemovedWhereverItIs(t *testing.T) {
	t.Parallel()

	ctx, home, tool := context.Background(), tempHome(t), agent(t, "opencode")
	plain := home.in(".config", "opencode", "opencode.json")
	other := home.in(".config", "opencode", "opencode.jsonc")

	put(t, plain, `{"mcp":{"mine":{"type":"local","command":["rtly","mcp"]}}}`)
	put(t, other, `{"mcp":{"servers":{"rtly":{"type":"local","command":["rtly","mcp"]}}}}`)

	if done := tool.Add(ctx, home, false); done.Action == Added || done.Action == Failed {
		t.Errorf("add: %+v", done)
	}

	mine := got(t, plain)
	done := tool.Remove(ctx, home, false, nil)

	if got(t, plain+".bak") != mine {
		t.Error("no copy of the entry that the user named")
	}

	if done.Action != Removed || strings.Contains(got(t, plain), "mine") ||
		strings.Contains(got(t, other), "rtly") {
		t.Errorf("remove: %+v", done)
	}
}

func TestAForeignEntryIsNamedWithoutItsSecrets(t *testing.T) {
	t.Parallel()

	for _, entry := range []map[string]any{
		{"command": "docker", "args": []any{"run", "-e", "TOKEN=abc"}},
		{"command": "docker run -e TOKEN=abc image"},
		{"url": "https://example.test/mcp?key=abc"},
	} {
		got := describe(entry)
		if strings.Contains(got, "abc") ||
			!strings.Contains(got, "docker") && !strings.Contains(got, "example.test") {
			t.Error(got)
		}
	}
}

func TestTheSharedSkillStaysWhileAConfigCannotBeRead(t *testing.T) {
	t.Parallel()

	ctx, home, cursor := context.Background(), tempHome(t), agent(t, "cursor")
	other := agent(t, "kiro")

	put(t, filepath.Join(home.in(".cursor"), "x"), "")
	cursor.Add(ctx, home, false)
	put(t, other.File(home), "{broken")
	cursor.Remove(ctx, home, false, nil)
	got(t, filepath.Join(sharedSkill(home), "SKILL.md"))
}

func TestASkillOfAnEarlierReleaseIsStillRtlys(t *testing.T) {
	t.Parallel()

	ctx, home, tool := context.Background(), tempHome(t), agent(t, "cursor")
	skill := filepath.Join(sharedSkill(home), "SKILL.md")
	record := filepath.Join(sharedSkill(home), recordName)

	put(t, filepath.Join(home.in(".cursor"), "x"), "")
	tool.Add(ctx, home, false)
	put(t, skill, "old text")
	put(t, record, recordLine("SKILL.md", []byte("old text")))
	tool.Add(ctx, home, false)

	_, err := os.Stat(skill + ".bak")
	if err == nil {
		t.Error("rtly kept a copy of its own earlier file")
	}

	put(t, skill, "old text")
	put(t, record, recordLine("SKILL.md", []byte("old text")))
	tool.Remove(ctx, home, false, nil)

	_, err = os.Stat(skill)
	if err == nil {
		t.Error("an earlier skill of rtly stays")
	}
}

func TestOnePastedCRLFDoesNotChangeEveryLineEnd(t *testing.T) {
	t.Parallel()

	home, tool := tempHome(t), agent(t, "cursor")

	put(t, tool.File(home), "{\n  \"a\": 1,\r\n  \"b\": 2\n}\n")
	tool.Add(context.Background(), home, false)

	if text := got(t, tool.File(home)); strings.Contains(text, "\r") {
		t.Errorf("%q", text)
	}
}

package assistants

import (
	"context"
	"strings"
	"testing"
)

func TestOtherLineBreaksInAYAMLConfigNeverBreakIt(t *testing.T) {
	t.Parallel()

	for _, code := range []rune{0x85, 0x2028, 0x2029} {
		lineBreak := string(code)
		for _, text := range []string{
			"# a" + lineBreak + "# b" + lineBreak + "# c\nextensions:\n  other:\n    cmd: o\n",
			"# a" + lineBreak + "# b\nextensions:\n  other:\n    cmd: o\n# end\n",
		} {
			addAndRemove(t, agent(t, "goose"), tempHome(t), text)
		}

		home, tool := tempHome(t), agent(t, "goose")
		put(t, tool.File(home), "extensions:"+lineBreak+"  other:"+lineBreak+"    cmd: o\n")
		tool.Add(context.Background(), home, false)
		added := strings.ReplaceAll(got(t, tool.File(home)), "\n", lineBreak)
		put(t, tool.File(home), added)

		done := tool.Remove(context.Background(), home, false, nil)
		if done.Action != Failed || got(t, tool.File(home)) != added ||
			!strings.Contains(done.Err.Error(), "Replace it with a normal line break") {
			t.Errorf("%U: %v %v %q", code, done.Action, done.Err, added)
		}
	}
}

func TestAConfigWithBareCarriageReturnsKeepsThem(t *testing.T) {
	t.Parallel()

	for agentID, before := range map[string]string{
		"cursor": "{\r  // mine\r  \"keep\": 1\r}\r",
		"codex":  "# mine\rkeep = 1\r",
		"hermes": "# mine\rmcp_servers:\r  other:\r    command: o\r",
	} {
		home, tool := tempHome(t), agent(t, agentID)
		put(t, tool.File(home), before)
		install(t, tool, home)

		done := tool.Add(context.Background(), home, false)
		if after := got(t, tool.File(home)); done.Action != Added || strings.Contains(after, "\n") {
			t.Errorf("%s: add: %v %v %q", agentID, done.Action, done.Err, after)
		}

		done = tool.Remove(context.Background(), home, false, nil)

		after := got(t, tool.File(home))
		if done.Action != Removed || strings.Contains(after, "\n") ||
			!strings.Contains(after, "mine\r") {
			t.Errorf("%s: remove: %v %v %q", agentID, done.Action, done.Err, after)
		}
	}
}

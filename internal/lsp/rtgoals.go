package lsp

import (
	"context"
	"strings"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/ide"
)

const (
	commandCopyGoal = "rattlery.copyGoal"
	kindQuickFix    = "quickfix"
)

// onLines gives the goals that are now between two lines of the file asked about.
func (c *checker) onLines(
	ctx context.Context, asked *Place, first, last int,
) (out []placed, note string) { //nolint:nonamedreturns // gocritic asks for names
	root, known := c.server.checkDir(asked.Doc.URI)

	if !known {
		return nil, ""
	}

	// Read before the lock, which a running check needs too.
	name := below(root, asked.Doc.Path)
	source, build := c.sources(ctx, root), diskBuild(root)

	c.mu.Lock()
	defer c.mu.Unlock()

	run := c.roots[root]
	if run == nil {
		return nil, ""
	}

	for _, one := range now(run, source) {
		if one.name == name && one.line >= first && one.line <= last {
			out = append(out, one)
		}
	}

	if len(out) > 0 {
		functions := run.history.Functions(
			ide.Read(name, source[name]),
			true,
			run.stale(source, build),
		)
		note = lost(functions, out[0].goal.Function)
	}

	return out, note
}

func lineAt(text string, offset int) int {
	return 1 + strings.Count(text[:min(max(offset, 0), len(text))], "\n")
}

//nolint:gocritic // Feature fixes the signature
func (c *checker) hover(ctx context.Context, at Place) string {
	line := lineAt(at.Doc.Text, at.Offset)
	found, note := c.onLines(ctx, &at, line, line)
	parts := make([]string, 0, len(found)+1)

	for _, one := range found {
		head := "**Open goal**"
		if one.change {
			head = "**Goal of an earlier text**"
		}

		parts = append(parts, told(head, one.goal))
	}

	if note != "" {
		parts = append(parts, note)
	}

	return strings.Join(parts, "\n\n")
}

func told(head string, goal *goals.Goal) string {
	body := strings.Join(append(append([]string(nil), goal.Facts...), "⊢ "+goal.Statement), "\n")
	out := head + "\n\n```\n" + body + "\n```"

	values := make([]string, 1, 1+len(goal.Example))
	values[0] = out

	for _, value := range goal.Example {
		values = append(values, "breaks with `"+value.Name+" = "+value.Text+"`")
	}

	return strings.Join(values, "\n\n")
}

//nolint:gocritic // Feature fixes the signature
func (c *checker) actions(ctx context.Context, at Place, span ide.Span) []Action {
	first, last := lineAt(at.Doc.Text, span.Start), lineAt(at.Doc.Text, span.End)
	found, _ := c.onLines(ctx, &at, first, last)

	var out []Action

	for _, one := range found {
		if one.goal.Answer == "" {
			continue
		}

		title := "Copy a proof template for " + one.goal.Function
		out = append(out, Action{
			Edit:  nil,
			Title: title, Kind: kindQuickFix, Preferred: false,
			Command: &Command{
				Title: title, Command: commandCopyGoal, Arguments: []any{one.goal.Answer},
			},
		})
	}

	return out
}

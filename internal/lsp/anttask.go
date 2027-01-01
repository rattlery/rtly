package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/ide"
)

const (
	codeGoal      = "Goal"
	commandType   = "rattlery.server.anttType"
	commandNormal = "rattlery.server.anttNormalForm"
	noAntt        = "antt was not run: it runs only for a file of a trusted folder"
	folderArg     = "folder"
	queryArg      = "query"
	textArg       = "text"
	askType       = "type"
)

var errAntt = errors.New("antt")

// holed is what antt says at a position.
type holed struct {
	Contents holedText `json:"contents"`
}

type holedText struct {
	Value string `json:"value"`
}

// withGoals adds to a hover the goal and context of every hole of the clause under the cursor.
func (p *anttProxy) withGoals(hover Handler) Handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		answer, err := hover(ctx, raw)
		if err != nil {
			return nil, err
		}

		passed, ok := p.passable(ctx, raw)
		if !ok {
			return answer, nil
		}

		said, whole := answer.(map[string]any)
		if answer != nil && !whole {
			return answer, nil
		}

		found := p.goalsAt(ctx, passed)
		if len(found) == 0 {
			return answer, nil
		}

		if said == nil {
			said = map[string]any{}
		}

		if contents, known := said["contents"].(map[string]any); known {
			if value, text := contents["value"].(string); text {
				found = append([]string{value}, found...)
			}
		}

		said["contents"] = markup{Kind: markdownKind, Value: strings.Join(found, "\n\n")}

		return said, nil
	}
}

// goalsAt asks antt about the holes of the clause that the cursor is not already on.
func (p *anttProxy) goalsAt(ctx context.Context, passed *request) []string {
	cursor, placed := passed.params["position"].(Position)
	if !placed {
		return nil
	}

	first, last := goals.Clause(passed.doc.Text, cursor.Line)

	p.mu.Lock()
	holes := slices.Clone(p.holes[passed.doc.URI])
	p.mu.Unlock()

	var out []string

	for _, hole := range holes {
		if hole.Start.Line < first || hole.Start.Line >= last || under(cursor, hole) {
			continue
		}

		passed.params["position"] = hole.Start

		var said holed

		body, err := passed.client.Call(ctx, methodHover, passed.params)
		if err == nil && json.Unmarshal(body, &said) == nil && said.Contents.Value != "" {
			out = append(out, said.Contents.Value)
		}
	}

	return out
}

func under(cursor Position, hole Range) bool {
	return cursor.Line == hole.Start.Line && cursor.Character >= hole.Start.Character &&
		cursor.Character < hole.End.Character
}

type ranged struct {
	Range Range `json:"range"`
}

// holesOf takes where the goals are, counted as antt does.
func holesOf(found []map[string]any) []Range {
	var out []Range

	for _, one := range found {
		if one["code"] != codeGoal {
			continue
		}

		var where ranged

		body, err := json.Marshal(one)
		if err == nil && json.Unmarshal(body, &where) == nil {
			out = append(out, where.Range)
		}
	}

	return out
}

//nolint:gocritic // Feature fixes the signature
func (p *anttProxy) actions(_ context.Context, place Place, span ide.Span) []Action {
	name := goals.NameAt(place.Doc.Text, span.Start)
	if !p.allowed(&place.Doc) || !goals.Defines(place.Doc.Text, name) {
		return nil
	}

	return []Action{
		offer("Show the type of "+name, commandType, place.Doc.URI, name),
		offer("Show the normal form of "+name, commandNormal, place.Doc.URI, name),
	}
}

func offer(title, command, uri, name string) Action {
	return Action{
		Edit: nil, Title: title, Kind: "", Preferred: false,
		Command: &Command{
			Title: title, Command: command,
			Arguments: []any{map[string]any{folderArg: uri, queryArg: name}},
		},
	}
}

// asked gives the file and name a command names, where antt may run on it.
func (p *anttProxy) named(params *commandParams) (string, CommandArgs, error) {
	var args CommandArgs

	if len(params.Arguments) != 1 {
		return "", args, &Error{Code: codeInvalidParams, Message: oneArgument}
	}

	args = params.Arguments[0]

	path, ok := PathOf(args.Folder)
	if !ok || args.Query == "" || strings.HasPrefix(args.Query, "-") {
		return "", args, &Error{Code: codeInvalidParams, Message: "a file and a name are needed"}
	}

	doc := Document{URI: args.Folder, Path: path, Text: "", Version: 0}
	if !p.server.inWorkspace(args.Folder) || !p.allowed(&doc) {
		return "", args, &Error{Code: codeInvalidParams, Message: noAntt}
	}

	return path, args, nil
}

// tell runs antt type or antt nf on the saved file and shows what it says.
func (p *anttProxy) tell(ctx context.Context, raw json.RawMessage) (any, error) {
	var params commandParams

	err := json.Unmarshal(raw, &params)
	if err != nil {
		return nil, &Error{Code: codeInvalidParams, Message: oneArgument}
	}

	path, args, err := p.named(&params)
	if err != nil {
		return nil, err
	}

	what := askType
	if params.Command == commandNormal {
		what = "nf"
	}

	said, err := p.run(ctx, path, what, args.Query)
	if err != nil {
		return nil, &Error{Code: codeInternal, Message: err.Error()}
	}

	text := args.Query + " : " + said
	if what == "nf" {
		text = args.Query + " = " + said
	}

	if open, known := p.server.opened(path); known && !saved(&open) {
		text = "From the saved file, not the unsaved text. " + text
	}

	p.server.Notify(methodShowMessage, shownMessage{Type: logInfo, Message: text})

	return map[string]string{textArg: text}, nil
}

func saved(doc *Document) bool {
	body, err := os.ReadFile(doc.Path)

	return err == nil && string(body) == doc.Text
}

func (p *anttProxy) run(ctx context.Context, path, what, name string) (string, error) {
	cmd, err := p.command(ctx, what, path, name)
	if err != nil {
		return "", err
	}

	cmd.Dir = filepath.Dir(path)
	cmd.WaitDelay = pipeWait
	noWindow(cmd)

	out, err := cmd.Output()

	var failed *exec.ExitError

	switch {
	case errors.As(err, &failed):
		return "", fmt.Errorf("%w %s: %s", errAntt, what, strings.TrimSpace(string(failed.Stderr)))
	case err != nil:
		return "", fmt.Errorf("antt %s: %w", what, err)
	default:
		return strings.TrimSpace(string(out)), nil
	}
}

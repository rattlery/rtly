package lsp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/ide"
)

const commandNotes = "rattlery.server.refactorNotes"

func registerRefactor(server *Server) {
	names := &navigator{server: server}

	server.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job:      Type,
		Langs:    []string{LanguageRattle},
		Actions:  names.refactorings,
		Commands: map[string]Handler{commandNotes: names.sayNotes},
	})
}

// refactorings offers every change of the selection as a ready edit.
//
//nolint:gocritic // the signature Feature asks for
func (n *navigator) refactorings(ctx context.Context, place Place, span ide.Span) []Action {
	if place.File == nil {
		return nil
	}

	now, err := n.read(ctx, place.Doc.Path)
	if err != nil {
		return nil
	}

	made := now.Refactorings(place.Doc.Path, span)

	// An edit of a file that is not open must start from what is on disk.
	if reachesBeyond(made, place.Doc.Path) {
		now, err = n.fresh(ctx, place.Doc.Path)
		if err != nil {
			return nil
		}

		made = now.Refactorings(place.Doc.Path, span)
	}

	lines := n.lines(now)
	out := make([]Action, 0, len(made))

	for index := range made {
		out = append(out, refactorAction(lines, place.Doc, &made[index]))
	}

	return out
}

// reachesBeyond tells whether one of the changes may touch more than the open file.
func reachesBeyond(made []ide.Refactoring, path string) bool {
	for index := range made {
		one := &made[index]
		elsewhere := slices.ContainsFunc(
			one.Edits,
			func(edit ide.Rewrite) bool { return edit.File != path },
		)

		if elsewhere || one.Group == ide.GroupMove || one.Group == ide.GroupRewrite {
			return true
		}
	}

	return false
}

func refactorAction(lines *lines, doc Document, made *ide.Refactoring) Action {
	// Of two edits at one place the insert has to come first.
	edits := slices.Clone(made.Edits)
	slices.SortStableFunc(edits, func(one, other ide.Rewrite) int {
		if one.At.Start != other.At.Start {
			return one.At.Start - other.At.Start
		}

		return one.At.End - other.At.End
	})

	changes := map[string][]TextEdit{}

	for _, edit := range edits {
		uri := doc.URI
		if edit.File != doc.Path {
			uri = fileURI(edit.File)
		}

		changes[uri] = append(
			changes[uri],
			TextEdit{NewText: edit.Text, Range: lines.span(edit.File, edit.At)},
		)
	}

	var say *Command
	if len(made.Notes) > 0 {
		say = &Command{
			Title:     made.Title,
			Command:   commandNotes,
			Arguments: []any{noted{Notes: made.Notes}},
		}
	}

	return Action{
		Title: made.Title, Kind: refactorKind(made.Group), Command: say, Preferred: false,
		Edit: &WorkspaceEdit{Changes: changes},
	}
}

func refactorKind(group string) string {
	switch group {
	case ide.GroupExtract:
		return "refactor.extract"
	case ide.GroupInline:
		return "refactor.inline"
	case ide.GroupMove:
		return "refactor.move"
	default:
		return "refactor.rewrite"
	}
}

// noted is the argument of the command an editor runs after a change that needs a look.
type noted struct {
	Notes []string `json:"notes"`
}

func (n *navigator) sayNotes(_ context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		Arguments []noted `json:"arguments"`
	}

	err := json.Unmarshal(raw, &params)
	if err != nil || len(params.Arguments) != 1 {
		return nil, &Error{Code: codeInvalidParams, Message: oneArgument}
	}

	n.server.Notify(methodShowMessage, shownMessage{
		Type: logWarning, Message: "rtly: " + strings.Join(params.Arguments[0].Notes, ". "),
	})

	return nil, nil //nolint:nilnil // the message is the whole answer
}

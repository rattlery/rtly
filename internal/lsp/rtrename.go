package lsp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/ide"
)

const (
	methodPrepareRename = "textDocument/prepareRename"
	methodRename        = "textDocument/rename"
	methodWillRename    = "workspace/willRenameFiles"
	methodShowMessage   = "window/showMessage"
)

type renameParams struct {
	NewName      string       `json:"newName"`
	TextDocument textDocument `json:"textDocument"`
	Position     Position     `json:"position"`
}

type fileRenamed struct {
	OldURI string `json:"oldUri"`
	NewURI string `json:"newUri"`
}

type filesRenamed struct {
	Files []fileRenamed `json:"files"`
}

type renamable struct {
	Placeholder string `json:"placeholder"`
	Range       Range  `json:"range"`
}

type shownMessage struct {
	Message string `json:"message"`
	Type    int    `json:"type"`
}

type annotated struct {
	AnnotationID string `json:"annotationId,omitempty"`
	NewText      string `json:"newText"`
	Range        Range  `json:"range"`
}

type versioned struct {
	Version *int   `json:"version"`
	URI     string `json:"uri"`
}

type documentEdit struct {
	TextDocument versioned   `json:"textDocument"`
	Edits        []annotated `json:"edits"`
}

type annotation struct {
	Label             string `json:"label"`
	Description       string `json:"description,omitempty"`
	NeedsConfirmation bool   `json:"needsConfirmation"`
}

type previewedEdit struct {
	Changes     map[string]annotation `json:"changeAnnotations"`
	DocumentSet []documentEdit        `json:"documentChanges"`
}

type renamer struct {
	*navigator
}

// offer adds one kind of thing to what the server offers for a workspace.
func (s *Server) offer(key string, value any) {
	held, ok := s.Capabilities["workspace"].(map[string]any)
	if !ok {
		held = map[string]any{}
		s.Capabilities["workspace"] = held
	}

	held[key] = value
}

func registerRename(server *Server) {
	names := &renamer{navigator: &navigator{server: server}}

	server.Capabilities["renameProvider"] = map[string]any{"prepareProvider": true}
	server.offer("fileOperations", map[string]any{
		"willRename": map[string]any{"filters": []any{
			map[string]any{"pattern": map[string]any{"glob": "**/*" + RattleExtension}},
			map[string]any{"pattern": map[string]any{"glob": "**", "matches": "folder"}},
		}},
	})

	registerFixes(server)
	server.Register(Feature{ //nolint:exhaustruct_v5 // what a feature does not offer stays unset
		Job:   Navigate,
		Langs: []string{LanguageRattle, LanguageAntt},
		Requests: map[string]Handler{
			methodPrepareRename: names.prepareRename,
			methodRename:        names.rename,
			methodWillRename:    names.moved,
		},
	})
}

func (r *renamer) prepareRename(ctx context.Context, raw json.RawMessage) (any, error) {
	var why string

	answer, err := r.at(func(spot *spotted) any {
		held, word, ok := spot.now.Renamable(spot.path, spot.offset)
		if !ok {
			why = spot.now.Undefined(spot.path, spot.offset)

			return nil
		}

		return renamable{Placeholder: word, Range: r.lines(spot.now).span(spot.path, held)}
	})(ctx, raw)
	if err == nil && why != "" {
		return nil, &Error{Code: codeRequestFailed, Message: why}
	}

	return answer, err
}

func (r *renamer) rename(ctx context.Context, raw json.RawMessage) (any, error) {
	var params renameParams

	err := json.Unmarshal(raw, &params)
	if err != nil {
		return nil, &Error{Code: codeInvalidParams, Message: err.Error()}
	}

	doc, open := r.server.Document(ctx, params.TextDocument.URI)
	if !open {
		return nil, nil //nolint:nilnil // the protocol's answer for nothing
	}

	now, err := r.fresh(ctx, doc.Path)
	if err != nil {
		return nil, err
	}

	made, ok := now.Rename(
		doc.Path,
		doc.Offset(params.Position, r.server.Encoding()),
		params.NewName,
	)
	if !ok {
		return nil, nil //nolint:nilnil // the protocol's answer for nothing
	}

	if made.Refused != "" {
		return nil, &Error{
			Code:    codeRequestFailed,
			Message: "rtly rename: " + strings.TrimPrefix(made.Refused, "rtly "),
		}
	}

	return r.answer(now, &made), nil
}

// moved gives the mod and use lines that follow files to their new names.
func (r *renamer) moved(ctx context.Context, raw json.RawMessage) (any, error) {
	var params filesRenamed

	err := json.Unmarshal(raw, &params)
	if err != nil {
		return nil, &Error{Code: codeInvalidParams, Message: err.Error()}
	}

	var (
		made ide.Renaming
		now  *ide.Snapshot
	)

	for _, file := range params.Files {
		old, known := PathOf(file.OldURI)
		renamed, named := PathOf(file.NewURI)

		if !known || !named {
			continue
		}

		if filepath.Ext(old) != RattleExtension {
			made.Notes = append(made.Notes, folderNotes(old)...)

			continue
		}

		now, err = r.fresh(ctx, old)
		if err != nil {
			return nil, err
		}

		one := now.Move(old, renamed)
		made.Edits = append(made.Edits, one.Edits...)
		made.Notes = append(made.Notes, one.Notes...)
	}

	if now == nil {
		r.tell(made.Notes)

		return nil, nil //nolint:nilnil // the protocol's answer for nothing
	}

	return r.answer(now, &made), nil
}

// folderNotes says that nothing follows a moved folder of modules.
func folderNotes(dir string) []string {
	found, err := filepath.Glob(filepath.Join(dir, "*"+RattleExtension))
	if err != nil || len(found) == 0 {
		return nil
	}

	return []string{"mod and use lines do not follow a moved folder: check them"}
}

// answer is the edit in the form the editor can show. Without a preview it holds the exact
// places alone, and a message names the others.
func (r *renamer) answer(now *ide.Snapshot, made *ide.Renaming) any {
	if r.server.previews {
		r.tell(made.Notes)

		return r.previewed(now, made)
	}

	lines := r.lines(now)
	plain := WorkspaceEdit{Changes: map[string][]TextEdit{}}
	said := slices.Clone(made.Notes)

	var left []string

	for _, edit := range made.Edits {
		uri, span := fileURI(edit.File), lines.span(edit.File, edit.At)
		if edit.Why == "" {
			plain.Changes[uri] = append(
				plain.Changes[uri],
				TextEdit{NewText: edit.Text, Range: span},
			)

			continue
		}

		left = append(left, filepath.Base(edit.File)+":"+
			strconv.Itoa(span.Start.Line+1)+" ("+edit.Why+")")
	}

	if len(left) > 0 {
		said = append(said, "not changed, check by hand: "+strings.Join(left, ", "))
	}

	r.tell(said)

	return plain
}

// previewed ticks the exact places and leaves each other one to its user.
func (r *renamer) previewed(now *ide.Snapshot, made *ide.Renaming) previewedEdit {
	lines := r.lines(now)
	out := previewedEdit{Changes: map[string]annotation{}, DocumentSet: nil}
	files := map[string]int{}
	reasons := map[string]string{}

	for _, edit := range made.Edits {
		uri := fileURI(edit.File)

		label, known := reasons[edit.Why]
		if !known {
			label = "rename" + strconv.Itoa(len(reasons))
			reasons[edit.Why] = label
			out.Changes[label] = annotationFor(edit.Why, made.Notes)
		}

		index, held := files[uri]
		if !held {
			index = len(out.DocumentSet)
			files[uri] = index
			out.DocumentSet = append(out.DocumentSet, documentEdit{
				TextDocument: versioned{Version: nil, URI: uri}, Edits: nil,
			})
		}

		out.DocumentSet[index].Edits = append(out.DocumentSet[index].Edits, annotated{
			AnnotationID: label, NewText: edit.Text, Range: lines.span(edit.File, edit.At),
		})
	}

	return out
}

func annotationFor(why string, notes []string) annotation {
	one := annotation{
		Label:             "Rename",
		Description:       strings.Join(notes, ". "),
		NeedsConfirmation: false,
	}
	if why != "" {
		one.Label, one.NeedsConfirmation = "Check: "+why, true
	}

	return one
}

func (r *renamer) tell(said []string) {
	if len(said) > 0 {
		r.server.Notify(methodShowMessage, shownMessage{
			Type: logWarning, Message: "rtly rename: " + strings.Join(said, ". "),
		})
	}
}

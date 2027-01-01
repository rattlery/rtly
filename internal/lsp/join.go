package lsp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/gaps"
	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	methodLenses      = "textDocument/codeLens"
	methodView        = "rattlery/view"
	methodViewChanged = "rattlery/viewChanged"
	langToml          = "toml"
	anttExtension     = ".antt"
	markupKey         = "value"
	markdownKind      = "markdown"
)

type asked struct {
	TextDocument textDocument `json:"textDocument"`
	Position     Position     `json:"position"`
	Range        Range        `json:"range"`
}

// spot is one request of a document: where it is and the features that answer for it.
type spot struct {
	features []*Feature
	place    Place
	span     ide.Span
}

type joiner func(context.Context, *spot) []any

func langOf(path string) string {
	switch {
	case filepath.Ext(path) == RattleExtension:
		return LanguageRattle
	case filepath.Ext(path) == anttExtension:
		return LanguageAntt
	case filepath.Base(path) == config.FileName:
		return langToml
	default:
		return ""
	}
}

// wire puts the registered features in front of the handlers that are there.
func (s *Server) wire() {
	if len(s.features) == 0 {
		return
	}

	s.join()
	s.own()
	s.commandsOfFeatures()
	s.Requests[methodView] = s.view
	s.Listeners = append(s.Listeners, s.follow, s.forget)

	if s.antt != nil {
		s.antt.wire()
	}
}

func (s *Server) has(offers func(*Feature) bool) bool {
	for index := range s.features {
		if offers(&s.features[index]) {
			return true
		}
	}

	return false
}

func (s *Server) join() {
	if s.has(func(one *Feature) bool { return one.Hover != nil }) {
		s.Capabilities["hoverProvider"] = true
		s.Requests[methodHover] = s.joinHover(s.Requests[methodHover])
	}

	if s.has(func(one *Feature) bool { return one.Complete != nil }) {
		if s.Capabilities["completionProvider"] == nil {
			s.Capabilities["completionProvider"] = map[string]any{}
		}

		s.joinList(methodCompletion, completions)
	}

	if s.has(func(one *Feature) bool { return one.Actions != nil }) {
		s.Capabilities["codeActionProvider"] = true
		s.joinList(methodActions, actions)
	}

	if s.has(func(one *Feature) bool { return one.Lenses != nil }) {
		s.Capabilities["codeLensProvider"] = map[string]any{}
		s.joinList(methodLenses, lenses)
	}

	if s.has(func(one *Feature) bool { return one.Hints != nil }) {
		s.Capabilities["inlayHintProvider"] = true
		s.joinList(methodHints, hintsOf)
	}
}

func completions(ctx context.Context, at *spot) []any {
	var out []any

	for _, one := range at.features {
		if one.Complete != nil {
			for _, found := range one.Complete(ctx, at.place) {
				out = append(out, found)
			}
		}
	}

	return out
}

func actions(ctx context.Context, at *spot) []any {
	var out []any

	for _, one := range at.features {
		if one.Actions != nil {
			for _, found := range one.Actions(ctx, at.place, at.span) {
				out = append(out, found)
			}
		}
	}

	return out
}

// VS Code keeps the order of lenses on a line only when they start in the same column.
func lenses(ctx context.Context, at *spot) []any {
	var found []Lens

	for _, one := range at.features {
		if one.Lenses != nil {
			found = append(found, one.Lenses(ctx, at.place)...)
		}
	}

	slices.SortStableFunc(
		found,
		func(a, b Lens) int { return cmp.Compare(lensRank(a), lensRank(b)) },
	)

	out := make([]any, len(found))
	for i, one := range found {
		out[i] = one
	}

	return out
}

const (
	rankGap = iota
	rankGoals
	rankOther
	rankCheck
)

func lensRank(one Lens) int {
	switch {
	case one.Command == nil:
	case one.Command.Command == commandGaps && !strings.HasPrefix(one.Command.Title, gaps.NoOther):
		return rankGap
	case one.Command.Command == commandShowGoals:
		return rankGoals
	case one.Command.Command == commandCheckFunction:
		return rankCheck
	default:
	}

	return rankOther
}

func hintsOf(ctx context.Context, at *spot) []any {
	var out []any

	for _, one := range at.features {
		if one.Hints != nil {
			for _, found := range one.Hints(ctx, at.place, at.span) {
				out = append(out, found)
			}
		}
	}

	return out
}

// spot is nil for a request of a document that no feature serves.
func (s *Server) spot(ctx context.Context, raw json.RawMessage) *spot {
	var params asked

	if json.Unmarshal(raw, &params) != nil {
		return nil
	}

	doc, open := s.Document(ctx, params.TextDocument.URI)
	if !open {
		return nil
	}

	features := s.serving(langOf(doc.Path))
	if len(features) == 0 {
		return nil
	}

	encoding := s.Encoding()

	return &spot{
		features: features,
		place: s.place(
			&doc,
			doc.Offset(params.Position, encoding),
		),
		span: ide.Span{
			Start: doc.Offset(params.Range.Start, encoding),
			End:   doc.Offset(params.Range.End, encoding),
		},
	}
}

func (s *Server) serving(lang string) []*Feature {
	var out []*Feature

	for index := range s.features {
		one := &s.features[index]
		if slices.Contains(one.Langs, lang) && !s.silenced(one.Job, lang) {
			out = append(out, one)
		}
	}

	return out
}

func (s *Server) place(doc *Document, offset int) Place {
	var file *ide.File

	if langOf(doc.Path) != langToml {
		file = ide.Read(doc.Path, doc.Text)
	}

	return Place{
		File: file, Now: s.project(doc.Path).Now(), Doc: *doc, Offset: offset,
	}
}

func (s *Server) joinList(method string, more joiner) {
	before := s.Requests[method]
	s.Requests[method] = func(ctx context.Context, raw json.RawMessage) (any, error) {
		var (
			base any
			err  error
		)

		if before != nil {
			base, err = before(ctx, raw)
			if err != nil {
				return nil, err
			}
		}

		where := s.spot(ctx, raw)
		if where == nil {
			if before == nil {
				return []any{}, nil
			}

			return base, nil
		}

		return appended(base, more(ctx, where))
	}
}

// appended adds to a list, or to the items of a completion list.
func appended(base any, more []any) (any, error) {
	body, err := json.Marshal(base)
	if err != nil {
		return nil, err //nolint:wrapcheck // the server words it
	}

	var (
		list   []any
		object map[string]any
	)

	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()

	if bytes.HasPrefix(body, []byte("{")) {
		err = decoder.Decode(&object)
		if items, ok := object["items"].([]any); ok {
			object["items"] = append(items, more...)

			return object, err //nolint:wrapcheck // the server words it
		}
	} else {
		err = decoder.Decode(&list)
	}

	return slices.Concat([]any{}, list, more), err
}

func (s *Server) joinHover(before Handler) Handler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var (
			base any
			err  error
		)

		if before != nil {
			base, err = before(ctx, raw)
			if err != nil {
				return nil, err
			}
		}

		where := s.spot(ctx, raw)
		if where == nil {
			return base, nil
		}

		var texts []string

		for _, one := range where.features {
			if one.Hover != nil {
				if said := one.Hover(ctx, where.place); said != "" {
					texts = append(texts, said)
				}
			}
		}

		if len(texts) == 0 {
			return base, nil
		}

		return hovered(base, texts)
	}
}

func hovered(base any, texts []string) (any, error) {
	body, err := json.Marshal(base)
	if err != nil {
		return nil, err //nolint:wrapcheck // the server words it
	}

	var out map[string]any

	err = json.Unmarshal(body, &out)
	if err != nil {
		return nil, err //nolint:wrapcheck // the server words it
	}

	if out == nil {
		out = map[string]any{}
	}

	if contents, ok := out["contents"].(map[string]any); ok {
		if said, ok := contents[markupKey].(string); ok {
			texts = append([]string{said}, texts...)
		}
	}

	out["contents"] = map[string]any{
		"kind": markdownKind, markupKey: strings.Join(texts, "\n\n---\n\n"),
	}

	return out, nil
}

// own adds the methods that one feature answers alone.
func (s *Server) own() {
	for index := range s.features {
		one := &s.features[index]
		for method, handler := range one.Requests {
			s.Requests[method] = func(ctx context.Context, raw json.RawMessage) (any, error) {
				var params asked

				if json.Unmarshal(raw, &params) == nil {
					path, ok := PathOf(params.TextDocument.URI)
					if ok && s.silenced(one.Job, langOf(path)) {
						return nil, nil //nolint:nilnil // the protocol's answer for nothing
					}
				}

				return handler(ctx, raw)
			}
		}
	}
}

func (s *Server) commandsOfFeatures() {
	owned := map[string]Handler{}
	for index := range s.features {
		maps.Copy(owned, s.features[index].Commands)
	}

	if len(owned) == 0 {
		return
	}

	names := slices.Collect(maps.Keys(owned))

	if provider, ok := s.Capabilities["executeCommandProvider"].(map[string]any); ok {
		if before, ok := provider["commands"].([]string); ok {
			names = append(names, before...)
		}
	}

	slices.Sort(names)
	s.Capabilities["executeCommandProvider"] = map[string]any{"commands": names}

	before := s.Requests[methodCommand]
	s.Requests[methodCommand] = func(ctx context.Context, raw json.RawMessage) (any, error) {
		var params commandParams

		err := json.Unmarshal(raw, &params)
		if err == nil {
			if handler := owned[params.Command]; handler != nil {
				return handler(ctx, raw)
			}
		}

		if before == nil {
			return nil, &Error{
				Code:    codeInvalidParams,
				Message: "unknown command " + params.Command,
			}
		}

		return before(ctx, raw)
	}
}

func (s *Server) view(ctx context.Context, raw json.RawMessage) (any, error) {
	var params ViewAsk

	err := json.Unmarshal(raw, &params)
	if err != nil {
		return nil, &Error{Code: codeInvalidParams, Message: err.Error()}
	}

	for index := range s.features {
		if show := s.features[index].Views[params.ID]; show != nil {
			return show(ctx, params)
		}
	}

	return nil, &Error{Code: codeInvalidParams, Message: "unknown view " + params.ID}
}

// readsFile says whether a change of the file on disk changes what a project reads.
func readsFile(path string) bool {
	lang := langOf(path)

	return lang == LanguageRattle || lang == LanguageAntt || filepath.Base(path) == lock.FileName
}

// follow keeps each project's reading up to date and tells the features of an edit.
func (s *Server) follow(method, path string) {
	doc, open := s.opened(path)
	s.reread(method, &doc, path, open)

	if !open || method == methodClose || method == methodWatched {
		return
	}

	tell := func(context.Context) {
		for _, one := range s.serving(langOf(path)) {
			if one.Changed != nil {
				s.background( //nolint:contextcheck // it outlives the request
					func(ctx context.Context) { one.Changed(ctx, s.place(&doc, 0)) },
				)
			}
		}
	}

	if method == methodChange {
		s.paused("changed "+path, tell)

		return
	}

	tell(s.life)
}

func (s *Server) reread(method string, doc *Document, path string, open bool) {
	lang := langOf(path)
	source := lang != "" && lang != langToml

	switch {
	case method == methodClose:
		if source {
			s.project(path).Close(path)
		}
	case method == methodWatched || method == methodSave:
		if readsFile(path) {
			s.project(path).Changed(path)
		}
	case source && open:
		s.project(path).Edit(path, doc.Text)
	default:
	}
}

func (s *Server) opened(path string) (Document, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, doc := range s.open {
		if doc.Path == path {
			return doc, true
		}
	}

	return Document{URI: "", Path: "", Text: "", Version: 0}, false
}

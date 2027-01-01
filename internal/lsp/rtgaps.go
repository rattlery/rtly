package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/rattlery/rtly/internal/gaps"
	"github.com/rattlery/rtly/internal/ide"
)

const (
	commandGaps        = "rattlery.server.contractGaps"
	commandTryContract = "rattlery.server.tryContract"
	noGapsLine         = "there is nothing to say about the contract of this function"
)

type contractGaps struct {
	server *Server
	finder *gaps.Finder
	one    sync.Mutex
}

type question struct {
	source *gaps.Source
	file   *ide.File
	item   *ide.Item
	args   gapArgs
}

type gapPage struct {
	Title    string       `json:"title"`
	Markdown string       `json:"markdown,omitempty"`
	Params   []gaps.Param `json:"params"`
}

type gapArgs struct {
	URI       string   `json:"uri"`
	Name      string   `json:"name"`
	Container string   `json:"container,omitempty"`
	Inputs    []string `json:"inputs,omitempty"`
	Draw      bool     `json:"draw,omitempty"`
}

func registerGaps(s *Server) {
	self := &contractGaps{server: s, finder: gaps.NewFinder(), one: sync.Mutex{}}

	s.Register(Feature{
		Hover: nil, Complete: nil, Actions: nil, Hints: nil, Requests: nil, Views: nil,
		Lenses:  self.lenses,
		Changed: self.changed,
		Commands: map[string]Handler{
			commandGaps: self.show, commandTryContract: self.try,
		},
		Langs: []string{LanguageRattle},
		Job:   Look,
	})
}

// changed looks for gaps, one file at a time, and gives up a text that was edited.
//
//nolint:gocritic // the signature is Feature's
func (g *contractGaps) changed(ctx context.Context, place Place) {
	if place.File == nil {
		return
	}

	g.one.Lock()
	defer g.one.Unlock()

	stale := func() bool {
		doc, open := g.server.Document(ctx, place.Doc.URI)

		return !open || doc.Version != place.Doc.Version
	}

	if stale() {
		return
	}

	g.finder.Source(place.File).All(ctx, stale)
	g.server.Refresh("lenses")
}

// lenses shows what is already known, and looks for nothing itself.
//
//nolint:gocritic // the signature is Feature's
func (g *contractGaps) lenses(ctx context.Context, place Place) []Lens {
	if place.File == nil {
		return nil
	}

	var out []Lens

	source := g.finder.Source(place.File)
	judged := g.server.judged(ctx, place)

	for index := range place.File.Items {
		item := &place.File.Items[index]
		if !gaps.Asked(item) {
			continue
		}

		found, _ := source.Kept(item)
		if found == nil {
			continue
		}

		title := found.Title()
		if len(found.Gaps) == 0 && !judged[item.Path] {
			title += ", not checked yet"
		}

		at := place.Doc.Position(item.At.Start, g.server.Encoding())
		out = append(out, Lens{
			Range: Range{Start: at, End: at},
			Command: &Command{
				Title: title, Command: commandGaps,
				Arguments: []any{gapArgs{
					URI: place.Doc.URI, Name: item.Name, Container: item.Container,
					Inputs: nil, Draw: false,
				}},
			},
		})
	}

	return out
}

// asked is the function that a command names, in the file as it reads now.
func (g *contractGaps) asked(ctx context.Context, raw json.RawMessage) (*question, error) {
	var params struct {
		Arguments []gapArgs `json:"arguments"`
	}

	err := json.Unmarshal(raw, &params)
	if err != nil || len(params.Arguments) != 1 {
		return nil, &Error{Code: codeInvalidParams, Message: oneArgument}
	}

	args := params.Arguments[0]

	doc, open := g.server.Document(ctx, args.URI)
	if !open || langOf(doc.Path) != LanguageRattle {
		return nil, &Error{Code: codeRequestFailed, Message: "the file is not open"}
	}

	file := ide.Read(doc.Path, doc.Text)

	for index := range file.Items {
		item := &file.Items[index]
		if item.Name == args.Name && item.Container == args.Container && gaps.Asked(item) {
			return &question{source: g.finder.Source(file), file: file, item: item, args: args}, nil
		}
	}

	return nil, &Error{Code: codeRequestFailed, Message: noGapsLine}
}

// show answers a click on the line: the inputs, and what else the contract accepts for them.
func (g *contractGaps) show(ctx context.Context, raw json.RawMessage) (any, error) {
	asked, err := g.asked(ctx, raw)
	if err != nil {
		return nil, err
	}

	found := asked.source.Find(ctx, asked.item)
	if found == nil {
		return nil, &Error{Code: codeRequestFailed, Message: noGapsLine}
	}

	lines := make([]string, 0, len(found.Gaps))
	for _, one := range found.Gaps {
		lines = append(lines, gapSentence(one.Inputs, one.Code, one.Also))
	}

	return g.said(asked, asked.item.Name+": "+found.Title(), lines), nil
}

// try answers for inputs that the user typed.
func (g *contractGaps) try(ctx context.Context, raw json.RawMessage) (any, error) {
	asked, err := g.asked(ctx, raw)
	if err != nil {
		return nil, err
	}

	got, err := asked.source.Try(ctx, asked.item, asked.args.Inputs)
	if errors.Is(err, gaps.ErrInput) {
		return nil, &Error{Code: codeInvalidParams, Message: err.Error()}
	}

	if errors.Is(err, gaps.ErrCount) || errors.Is(err, gaps.ErrNotRead) {
		return nil, &Error{Code: codeRequestFailed, Message: err.Error()}
	}

	if err != nil {
		return nil, fmt.Errorf("trying the function: %w", err)
	}

	line := trialSentence(got.Given, &got)

	return g.said(asked, asked.item.Name, []string{line}), nil
}

// said is the answer as a page, also shown as a message to an editor that cannot draw it.
func (g *contractGaps) said(asked *question, title string, lines []string) gapPage {
	if !asked.args.Draw {
		g.server.Notify(methodShowMessage, shownMessage{
			Type: logInfo, Message: strings.Join(append([]string{title + "."}, lines...), " "),
		})
	}

	return gapPage{
		Title:    title,
		Markdown: strings.Join(lines, "\n\n"),
		Params:   gaps.Params(asked.file, asked.item),
	}
}

func trialSentence(given string, got *gaps.Trial) string {
	switch {
	case !got.Allowed && given == "":
		return "The requires clauses do not allow a call."
	case !got.Allowed:
		return "The requires clauses do not allow " + given + "."
	case got.Panics && given == "":
		return "The code panics."
	case got.Panics:
		return "The code panics for " + given + "."
	case len(got.Also) == 0:
		return gives(given, got.Code) + ". No other answer that the contract accepts was found."
	default:
		return gapSentence(given, got.Code, got.Also)
	}
}

func gapSentence(inputs, code string, also []string) string {
	listed := also[len(also)-1]
	if len(also) > 1 {
		listed = strings.Join(also[:len(also)-1], ", ") + " and " + listed
	}

	return gives(inputs, code) + ". The contract also allows " + listed + "."
}

// gives says what the code gives, for a function with or without parameters.
func gives(inputs, code string) string {
	if inputs == "" {
		return "The code gives " + code
	}

	return "For " + inputs + " the code gives " + code
}

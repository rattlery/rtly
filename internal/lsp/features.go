package lsp

import (
	"context"

	"github.com/rattlery/rtly/internal/ide"
)

// Job is what a feature does for the user.
type Job uint8

const (
	Look Job = iota
	Navigate
	Type
	Errors
	Run
	Packages
)

type Diagnostic struct {
	Code     string `json:"code,omitempty"`
	Source   string `json:"source"`
	Message  string `json:"message"`
	Range    Range  `json:"range"`
	Severity int    `json:"severity"`
}

// Feature is what one part of the editor support offers. Hover, Complete, Actions, Lenses and
// Hints of several features are joined in the order of registration.
type Feature struct {
	// Hover answers in Markdown.
	Hover    func(context.Context, Place) string
	Complete func(context.Context, Place) []Completion
	Actions  func(context.Context, Place, ide.Span) []Action
	Lenses   func(context.Context, Place) []Lens
	Hints    func(context.Context, Place, ide.Span) []Hint
	// Changed runs after an edit, in the background.
	Changed            func(context.Context, Place)
	Requests, Commands map[string]Handler
	Views              map[string]func(context.Context, ViewAsk) (Page, error)
	// Langs holds "rattle", "antt" or "toml".
	Langs []string
	Job   Job
}

// Register adds a feature before Serve.
//
//nolint:gocritic // features are written as values where they register
func (s *Server) Register(f Feature) { s.features = append(s.features, f) }

// Publish shows the diagnostics of one source, which replace only its own.
func (*Server) Publish(_, _ string, _ []Diagnostic) {}

// Refresh asks the editor to ask again, for "lenses", "hints", "tokens" or "view:goals".
func (*Server) Refresh(_ ...string) {}

// Can tells what may be done for a document.
func (*Server) Can(_ string) Can {
	return Can{Trusted: false, Offline: false, Linux: false, Toolchain: false}
}

package lsp

import (
	"context"
	"maps"
	"slices"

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

// ServeFeatures registers every feature of the editor support.
func (s *Server) ServeFeatures() {
	for _, register := range []func(*Server){
		registerNames, registerTypes, registerShape, registerTyping, registerRename, registerContracts,
		registerPromises, registerGoals, registerRun, registerPackages, registerProject, registerTrust,
		registerRecord, registerRefactor, registerExpand, registerFormat, registerAntt, registerGaps,
	} {
		register(s)
	}
}

// Clashes lists the methods, commands and views that more than one part of the server claims.
func (s *Server) Clashes() []string {
	methods, commands, views := map[string]int{}, map[string]int{}, map[string]int{}

	for method := range s.Requests {
		methods[method]++
	}

	// The joined methods have one owner here, which no single feature may take.
	for _, method := range []string{
		methodHover, methodCompletion, methodActions, methodLenses, methodHints, methodView,
	} {
		methods[method] = 1
	}

	for command := range runs() {
		commands[command]++
	}

	for index := range s.features {
		count(methods, s.features[index].Requests)
		count(commands, s.features[index].Commands)
		count(views, s.features[index].Views)
	}

	return slices.Concat(twice(methods), twice(commands), twice(views))
}

func count[V any](into map[string]int, claimed map[string]V) {
	for name := range claimed {
		into[name]++
	}
}

func twice(claimed map[string]int) []string {
	var out []string

	for _, name := range slices.Sorted(maps.Keys(claimed)) {
		if claimed[name] > 1 {
			out = append(out, name)
		}
	}

	return out
}

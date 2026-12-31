package lsp

import (
	"context"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/ide"
)

// pathStep is from a name of a path to the one before it, past the "::".
const pathStep = 2

// parametersOf is the names of the parameters of a function signature, without self, and whether
// it takes self. A parameter that is a pattern has no name.
func parametersOf(signature string) ([]string, bool) {
	doc := newShaped(&Document{URI: "", Path: "", Text: signature, Version: 0}, UTF8)
	open := doc.parameterList()

	closed, ok := doc.match[open]
	if !ok {
		return nil, false
	}

	var names []string

	self := false

	for _, part := range doc.parts(open, closed) {
		colon := part[0]
		for colon < part[1] && doc.sign(colon) != ":" {
			colon++
		}

		switch {
		case doc.word(colon-1) == "self":
			self = true
		case colon == part[1] || colon-part[0] > len([]string{"mut", "name"}):
			names = append(names, "")
		default:
			names = append(names, strings.TrimPrefix(doc.word(colon-1), "r#"))
		}
	}

	return names, self
}

// parameterList is the place of the bracket that opens the parameters of a signature.
func (d *shaped) parameterList() int {
	open := 0
	for open < len(d.lexemes) && d.word(open) != "fn" {
		open++
	}

	// Past the generics, whose "->" closes no angle bracket.
	for angles := 0; open < len(d.lexemes) && (angles > 0 || d.sign(open) != "("); open++ {
		angles += d.angle(open)
	}

	return open
}

// angle is how a sign changes the depth of angle brackets.
func (d *shaped) angle(place int) int {
	switch d.sign(place) {
	case "<":
		if d.sign(place-1) == "::" || d.word(place-1) != "" {
			return 1
		}
	case ">":
		return -1
	default:
	}

	return 0
}

// parts is the places of the lexemes of each part between the commas of a bracket group.
func (d *shaped) parts(open, closed int) [][2]int {
	var out [][2]int

	start, angles := open+1, 0

	for place := open + 1; place <= closed; place++ {
		if inner, ok := d.match[place]; ok && inner > place {
			place = inner

			continue
		}

		angles = max(angles+d.angle(place), 0)

		if place == closed || d.sign(place) == "," && angles == 0 {
			if place > start {
				out = append(out, [2]int{start, place})
			}

			start = place + 1
		}
	}

	return out
}

// argument is what a call gives for a parameter. A literal and a name are plain, and anything
// more than that is not.
type argument struct {
	name           string
	literal, plain bool
}

func (d *shaped) argument(part [2]int) argument {
	place := part[0]
	for place < part[1] && (d.sign(place) == "&" || d.sign(place) == "-" || d.word(place) == "mut") {
		place++
	}

	if place+1 == part[1] && d.isLiteral(place) {
		return argument{name: "", literal: true, plain: true}
	}

	name := d.lastOfPath(place, part[1])

	return argument{name: strings.TrimPrefix(name, "r#"), literal: false, plain: name != ""}
}

func (d *shaped) isLiteral(place int) bool {
	return d.lexemes[place].Class == lexLiteral || d.word(place) == "true" ||
		d.word(place) == "false"
}

// lastOfPath is the last name of the lexemes, when they are only names joined by "." or "::".
func (d *shaped) lastOfPath(place, end int) string {
	last := ""

	for ; place < end; place += pathStep {
		last = d.word(place)
		if last == "" || place+1 < end && d.sign(place+1) != "." && d.sign(place+1) != "::" {
			return ""
		}
	}

	return last
}

//nolint:gocritic // the signature is that of Feature.Hints
func (s *Server) parameterHints(ctx context.Context, place Place, within ide.Span) []Hint {
	if place.File == nil || place.File.Lang != ide.Rattle || !s.hintsWanted() {
		return nil
	}

	doc := newShaped(&place.Doc, s.Encoding())
	asked := map[string]*callee{}

	var out []Hint

	for name := doc.lexemeAt(within.Start); name < len(doc.lexemes); name++ {
		if doc.lexemes[name].At.Start >= within.End || ctx.Err() != nil {
			break
		}

		made, ok := doc.callAt(name)
		if !ok {
			continue
		}

		called, known := asked[made.path]
		if !known {
			called = calledAt(place.Now, doc, name)
			asked[made.path] = called
		}

		if called != nil {
			out = append(out, doc.argumentHints(called, &made)...)
		}
	}

	return out
}

func (s *Server) hintsWanted() bool {
	settings := s.Chosen()

	return settings.Hints == nil || *settings.Hints
}

type callee struct {
	names []string
	self  bool
}

type call struct {
	// path is the callee as written, with a point before a method.
	path   string
	parts  [][2]int
	method bool
}

// callAt is the call of the name at a place, when one of its arguments is plain enough to hint.
func (d *shaped) callAt(name int) (call, bool) {
	none := call{path: "", parts: nil, method: false}

	closed, ok := d.match[name+1]
	if !ok || d.sign(name+1) != "(" || d.word(name) == "" || d.word(name-1) == "fn" {
		return none, false
	}

	parts := d.parts(name+1, closed)
	if !slices.ContainsFunc(parts, func(part [2]int) bool { return d.argument(part).plain }) {
		return none, false
	}

	start := name
	for d.sign(start-1) == "::" && d.word(start-pathStep) != "" {
		start -= pathStep
	}

	out := call{
		path:  d.text(ide.Span{Start: d.lexemes[start].At.Start, End: d.lexemes[name].At.End}),
		parts: parts, method: d.sign(start-1) == ".",
	}
	if out.method {
		out.path = "." + out.path
	}

	return out, true
}

// calledAt is the parameters of the function named at a place, when every target agrees.
func calledAt(now *ide.Snapshot, doc *shaped, place int) *callee {
	var out *callee

	targets := now.At(doc.file.Path, doc.lexemes[place].At.Start)
	for index := range targets {
		if targets[index].Item.Kind != ide.Func {
			return nil
		}

		names, self := parametersOf(targets[index].Item.Signature)
		if out != nil && (out.self != self || !slices.Equal(out.names, names)) {
			return nil
		}

		out = &callee{names: names, self: self}
	}

	return out
}

func (d *shaped) argumentHints(called *callee, made *call) []Hint {
	parts := made.parts
	// Called by its path, a method takes self as its first argument.
	if called.self && !made.method && len(parts) > 0 {
		parts = parts[1:]
	}

	if len(parts) != len(called.names) || made.method && !called.self {
		return nil
	}

	var out []Hint

	for index, part := range parts {
		name := called.names[index]
		if !d.argument(part).needs(name) {
			continue
		}

		out = append(out, Hint{
			Label: name + ":", Tooltip: "",
			Position:    d.position(d.lexemes[part[0]].At.Start),
			PaddingLeft: false, PaddingRight: true,
		})
	}

	return out
}

// needs tells whether the name of the parameter says something the argument does not.
func (a argument) needs(parameter string) bool {
	return parameter != "" && parameter != "_" && a.plain && (a.literal || a.name != parameter)
}

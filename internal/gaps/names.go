package gaps

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rattlery/rtly/internal/ide"
)

const maxGlobs = 64

// edge says which module, impl or trait the text is in from a place on. It is nil outside all.
type edge struct {
	in *ide.Item
	at int
}

// edges lists where the text passes into and out of a module, an impl or a trait.
func edges(file *ide.File) []edge {
	var (
		out  []edge
		open []*ide.Item
	)

	leave := func(before int) {
		for len(open) > 0 && open[len(open)-1].Body.End <= before {
			end := open[len(open)-1].Body.End
			open = open[:len(open)-1]

			var outer *ide.Item
			if len(open) > 0 {
				outer = open[len(open)-1]
			}

			out = append(out, edge{in: outer, at: end})
		}
	}

	for index := range file.Items {
		item := &file.Items[index]
		if !holds(item.Kind) || item.Body.End <= item.Body.Start {
			continue
		}

		leave(item.Body.Start)

		open = append(open, item)
		out = append(out, edge{in: item, at: item.Body.Start})
	}

	leave(len(file.Text))

	return out
}

func holds(kind ide.Kind) bool {
	return kind == ide.Module || kind == ide.Impl || kind == ide.Trait
}

// inside is the innermost module, impl or trait around a place of the file.
func (s *Source) inside(at int) *ide.Item {
	found, _ := slices.BinarySearchFunc(
		s.edges,
		at+1,
		func(one edge, want int) int { return one.at - want },
	)
	if found == 0 {
		return nil
	}

	return s.edges[found-1].in
}

// module is the module around a place of the file, or nil for the file itself. Only what
// stands in it can be named bare, and neither what an impl nor what a trait holds.
func (s *Source) module(at int) *ide.Item {
	out := s.inside(at)
	for out != nil && out.Kind != ide.Module {
		out = s.inside(out.At.Start)
	}

	return out
}

// generics are the names that an impl or a trait around the function declares in its
// angle brackets. Each stands there for something else than it does outside.
func (s *Source) generics(item *ide.Item) []string {
	var out []string

	for one := s.inside(item.At.Start); one != nil; one = s.inside(one.At.Start) {
		if one.Kind == ide.Module {
			continue
		}

		need(one.Body.Start-one.Whole.Start <= maxText)

		words := scan(s.file.Text[one.Whole.Start:one.Body.Start])
		for !words.done() && words.peek() != "impl" && words.peek() != "trait" {
			words.pos++
		}

		if words.next() == "trait" {
			words.next()
		}

		out = append(out, words.declaredInAngles()...)
	}

	return out
}

// declaredInAngles reads the names that a list of generic parameters declares.
func (c *cursor) declaredInAngles() []string {
	var out []string

	if c.peek() != "<" {
		return out
	}

	depth, first := 0, false

	for {
		switch text := c.next(); text {
		case "<", "<<":
			depth += len(text)
			first = depth == 1
		case ">", ">>":
			depth -= len(text)
		case ",":
			first = depth == 1
		case "const":
		default:
			if first {
				out = append(out, text)
				first = false
			}
		}

		if depth <= 0 {
			return out
		}
	}
}

// openToGlobs says that no glob import can give a name of the function another meaning.
func (u *unit) openToGlobs() bool {
	seen := 0

	for _, one := range u.file.Uses {
		if one.Name != "*" || strings.HasPrefix(one.Path, "native::") {
			continue
		}

		seen++
		if seen > maxGlobs || one.InContract || u.source.module(one.At.Start) == u.module {
			return true
		}
	}

	return false
}

// ownMethod says that a method of this name may be one of the file's or of an imported trait,
// not the one of the language.
func (u *unit) ownMethod(name string) bool {
	return u.defines(name) || slices.ContainsFunc(u.file.Uses, func(one ide.Use) bool {
		first, _ := utf8.DecodeRuneInString(one.Name)

		return !one.InContract && !strings.HasPrefix(one.Path, "native::") &&
			(unicode.IsUpper(first) || one.Name == "_")
	})
}

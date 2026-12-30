package lsp

import (
	"context"
	"path"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/ide"
)

// The client's own commands. A lens hands each one {folder, target}.
const (
	commandRun   = "rattlery.run"
	commandBuild = "rattlery.build"
	commandTest  = "rattlery.runTests"
)

func registerRun(s *Server) {
	found := newRunner(s)
	s.Listeners = append(s.Listeners, found.listen)
	s.Register(Feature{
		Hover: nil, Complete: nil, Actions: nil, Lenses: found.lenses, Hints: nil, Changed: nil,
		Requests: map[string]Handler{methodTests: found.list, methodRunTests: found.runTests},
		Commands: nil, Views: nil, Langs: []string{LanguageRattle}, Job: Run,
	})
}

// lenses offers Run and Build above main and Test above each test, where they can run.
//
//nolint:gocritic // Feature fixes the signature
func (r *runner) lenses(_ context.Context, place Place) []Lens {
	if place.File == nil || r.blocked(place.Doc.URI) != "" {
		return nil
	}

	found := entryPoints(place.File)

	root, known := r.server.ProjectDir(place.Doc.URI)
	if !known || len(found.mains)+len(found.tests) == 0 {
		return nil
	}

	targets := claims.Targets(root)
	file := below(root, place.Doc.Path)

	programs := packageTargets(targets, file, func(one claims.Target) bool { return one.Program })
	checks := packageTargets(targets, file, func(one claims.Target) bool { return one.Test })
	folder := fileURI(root)

	var out []Lens

	add := func(spans []ide.Span, title, command string, near []claims.Target) {
		for _, span := range spans {
			over := Range{
				Start: place.Doc.Position(span.Start, r.server.Encoding()),
				End:   place.Doc.Position(span.End, r.server.Encoding()),
			}

			for index := range near {
				label := near[index].Label

				shown := title
				if len(near) > 1 {
					shown += " " + label[strings.LastIndexByte(label, ':')+1:]
				}

				out = append(out, Lens{
					Command: &Command{
						Title: shown, Command: command,
						Arguments: []any{map[string]string{"folder": folder, "target": label}},
					},
					Range: over,
				})
			}
		}
	}

	add(found.mains, "Run", commandRun, programs)
	add(found.mains, "Build", commandBuild, programs)
	add(found.tests, "Test", commandTest, checks)

	return out
}

// spans are where the names of main and of the test functions stand.
type spans struct{ mains, tests []ide.Span }

func entryPoints(file *ide.File) spans {
	var found spans

	for index := range file.Items {
		switch item := &file.Items[index]; {
		case item.Kind != ide.Func:
		case item.Test:
			found.tests = append(found.tests, item.At)
		case item.Path == "main":
			found.mains = append(found.mains, item.At)
		default:
		}
	}

	return found
}

// packageTargets gives the wanted targets of the nearest package above file that has Rattle rules.
func packageTargets(
	targets []claims.Target, file string, wanted func(claims.Target) bool,
) []claims.Target {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		var out []claims.Target

		found := false

		for _, one := range targets {
			if path.Dir(one.File) != dir {
				continue
			}

			found = true

			if wanted(one) {
				out = append(out, one)
			}
		}

		if found || dir == "." {
			return out
		}
	}
}

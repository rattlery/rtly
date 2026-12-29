package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
	localclaims "github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/say"
)

var errLeftOut = errors.New("was left out of the build, since rtly cannot check it here")

type prover interface {
	prove(ctx context.Context, dir string) ([]libraryRun, error)
}

// sourceShape is what the source of a Bazel package declares, and what of it can be built.
type sourceShape struct {
	bundle   claims.Bundle
	declared []string
}

func readShape(dir string, opts claims.Options) sourceShape {
	var out sourceShape

	if !recheck.UsesBazel(dir) {
		return out
	}

	// The runner reports a package that cannot be read.
	out.bundle, _ = claims.Package(dir, opts) //nolint:errcheck // see above

	names, err := localclaims.Declared(dir)
	if err != nil {
		names = []string{""}
	}

	out.declared = names

	return out
}

func (s *sourceShape) leftOut() []libraryRun {
	var out []libraryRun

	for _, name := range s.declared {
		same := func(lib libraryRun) bool { return lib.name == name }
		planned := func(plan claims.Plan) bool { return plan.Library == name }

		if !slices.ContainsFunc(out, same) && !slices.ContainsFunc(s.bundle.Libraries, planned) {
			out = append(out, libraryRun{
				name: name, outcome: notChecked, statuses: nil, why: errLeftOut, tests: nil,
			})
		}
	}

	return out
}

// unsaid names what the source leaves unproved or assumes and the claims do not show.
func (s *sourceShape) unsaid(file *claims.Claims) []string {
	out := s.unsaidModules(file.UnprovedModules)

	for _, prop := range s.bundle.Properties {
		idx := slices.IndexFunc(file.Properties, func(said claims.Property) bool {
			return said.Covers == prop.Covers && sameName(said.Name, prop.Name)
		})

		switch {
		case idx < 0 && prop.Status != diff.StatusProved:
			out = append(out, claimNamed(prop.Name)+" is only assumed")
		case idx >= 0 && prop.Scope != "" && file.Properties[idx].Scope == "":
			out = append(out, claimNamed(prop.Name)+" "+limit(prop.Scope))
		default:
		}
	}

	return out
}

// claimNamed words the name "library::claim" for a sentence.
func claimNamed(name string) string {
	lib, claim, found := strings.CutLast(name, "::")
	if !found {
		return fmt.Sprintf("the claim %q", name)
	}

	return fmt.Sprintf("the claim %q of %s", claim, lib)
}

func limit(scope string) string {
	if scope == claims.ForeignScope {
		return scope
	}

	return fmt.Sprintf("holds only with this limit: %q", scope)
}

func (s *sourceShape) unsaidModules(said []string) []string {
	var out []string

	for _, module := range s.bundle.Unproved {
		if !slices.ContainsFunc(said, func(one string) bool { return sameName(one, module) }) {
			out = append(out, "module "+module+" is not proved")
		}
	}

	return out
}

// sameName holds for two names of which one may carry a library or module more than the other.
func sameName(one, other string) bool {
	return one == other || strings.HasSuffix(one, "::"+other) || strings.HasSuffix(other, "::"+one)
}

func sayShape(out io.Writer, file *claims.Claims, ran *reproduction) {
	for _, warning := range ran.shape.bundle.Warnings {
		say.Printf(out, "warning: %s\n", safe(warning))
	}

	sayLibraries(out, ran.libs)

	if unsaid := ran.shape.unsaid(file); len(unsaid) > 0 {
		for idx := range unsaid {
			unsaid[idx] = safe(unsaid[idx])
		}

		say.Printf(out, "warning: the source shows limits that the publisher's claims "+
			"do not mention: %s\n", strings.Join(unsaid, "; "))
	}

	open := 0

	for _, result := range ran.results {
		if result.outcome == notChecked {
			open++
		}
	}

	if open > 0 {
		say.Printf(out, "%d claims not checked\n", open)
	}
}

func sayLibraries(out io.Writer, libs []libraryRun) {
	for idx := range libs {
		lib := &libs[idx]

		switch {
		case lib.outcome == refused:
			say.Printf(out, "warning: Rattle refused a proof of %s\n", lib.label())
		case lib.outcome == notChecked && !errors.Is(lib.why, errLeftOut):
			say.Printf(out, "warning: %s\n", lib.reason())
		default:
		}
	}
}

func proofs(ctx context.Context, run prover, dir string) ([]libraryRun, error) {
	libs, err := run.prove(ctx, dir)

	switch {
	case ctx.Err() != nil || errors.Is(err, errStopped):
		return nil, errStopped
	case err != nil:
		return nil, fmt.Errorf("%w: %w", errCannotRun, err)
	default:
		return libs, nil
	}
}

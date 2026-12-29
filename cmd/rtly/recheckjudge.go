package main

import (
	"errors"
	"slices"
	"strings"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/diff"
)

type outcome int

const (
	notChecked outcome = iota
	refused
	vanished
	held
)

type libraryRun struct {
	why      error
	name     string
	statuses []recheck.Status
	// tests names those that did not pass where every proof did.
	tests   []string
	outcome outcome
}

func (l *libraryRun) label() string {
	if l.name == "" {
		return "a library without a readable name"
	}

	return "library " + safe(l.name)
}

func (l *libraryRun) reason() string {
	if errors.Is(l.why, errLeftOut) {
		return l.label() + " " + l.why.Error()
	}

	return l.label() + " did not build: " + l.why.Error()
}

type judged struct {
	doubt   string
	owners  []int
	outcome outcome
	counts  bool
}

func judge(claimed []claims.Property, libs []libraryRun) ([]judged, error) {
	shown := make([]evidence, len(libs))

	for idx := range libs {
		var err error

		shown[idx], err = evidenceOf(claimed, &libs[idx])
		if err != nil {
			return nil, err
		}
	}

	noneProved := !slices.ContainsFunc(claimed, func(claim claims.Property) bool {
		return claim.Status == diff.StatusProved
	})
	out := make([]judged, len(claimed))

	for idx := range claimed {
		claim := &claimed[idx]
		owners := ownersOf(claim.Covers, libs)
		result := settle(libs, shown, owners, idx)
		out[idx] = judged{
			doubt:   doubtOf(shown, owners, idx, result),
			owners:  owners,
			outcome: result,
			counts: claim.Status == diff.StatusProved ||
				noneProved && !strings.HasPrefix(claim.Scope, claims.LeftOpen),
		}
	}

	return out, nil
}

func ownersOf(covers string, libs []libraryRun) []int {
	name, _, _ := strings.Cut(covers, "::")

	all := make([]int, 0, len(libs))

	var named, unnamed []int

	for idx := range libs {
		all = append(all, idx)

		switch libs[idx].name {
		case name:
			named = append(named, idx)
		case "":
			unnamed = append(unnamed, idx)
		default:
		}
	}

	switch {
	case name == "" || len(libs) == 1:
		return all
	case len(named) > 0:
		return named
	default:
		return unnamed
	}
}

func settle(libs []libraryRun, shown []evidence, owners []int, claim int) outcome {
	ended := func(want outcome) func(int) bool {
		return func(owner int) bool { return libs[owner].outcome == want }
	}

	switch {
	case len(owners) == 0:
		return vanished
	case slices.ContainsFunc(owners, ended(refused)):
		return refused
	case slices.ContainsFunc(owners, ended(notChecked)):
		return notChecked
	case slices.ContainsFunc(owners, func(owner int) bool { return shown[owner].said[claim] }),
		!slices.ContainsFunc(owners, func(owner int) bool { return !shown[owner].each[claim] }):
		return held
	default:
		return vanished
	}
}

func doubtOf(shown []evidence, owners []int, claim int, result outcome) string {
	if result == vanished {
		for _, owner := range owners {
			if why := shown[owner].doubts[claim]; why != "" {
				return why
			}
		}
	}

	return ""
}

type evidence struct {
	said, each []bool
	doubts     []string
}

func evidenceOf(claimed []claims.Property, lib *libraryRun) (evidence, error) {
	out := evidence{said: make([]bool, len(claimed)), each: make([]bool, len(claimed)), doubts: nil}

	props, _, err := recheck.Judge(claimed, lib.statuses)
	if err != nil {
		return out, err //nolint:wrapcheck // the caller words it
	}

	out.doubts, err = recheck.InDoubt(claimed, lib.statuses)
	if err != nil {
		return out, err //nolint:wrapcheck // the caller words it
	}

	names, covering := map[string][]recheck.Status{}, map[string][]recheck.Status{}

	for idx := range lib.statuses {
		stat := &lib.statuses[idx]
		names[stat.Name] = append(names[stat.Name], *stat)
		covering[stat.Covers] = append(covering[stat.Covers], *stat)
	}

	for idx := range claimed {
		claim := &claimed[idx]
		if out.doubts[idx] != "" {
			continue
		}

		out.said[idx] = props[idx].Proved || shorter(claim, covering[claim.Covers])
		out.each[idx] = claim.Covers == "" && provedAs(claim, names[lib.name+"::"+claim.Name])
	}

	return out, nil
}

func shorter(claim *claims.Property, covering []recheck.Status) bool {
	if claim.Covers == "" {
		return false
	}

	var found []recheck.Status

	for idx := range covering {
		stat := &covering[idx]
		prefix, cut := strings.CutSuffix(claim.Name, "::"+stat.Name)

		if cut && strings.HasPrefix(claim.Covers+"::", prefix+"::") {
			found = append(found, *stat)
		}
	}

	return provedAs(claim, found)
}

func provedAs(claim *claims.Property, found []recheck.Status) bool {
	if len(found) != 1 {
		return false
	}

	stat := found[0]
	stat.Name = claim.Name

	props, _, err := recheck.Judge([]claims.Property{*claim}, []recheck.Status{stat})

	return err == nil && props[0].Proved
}

type ending struct{ failed, open, reasons []string }

func endingOf(claimed []claims.Property, libs []libraryRun, results []judged) ending {
	var out ending

	add := func(list *[]string, text string) {
		if !slices.Contains(*list, text) {
			*list = append(*list, text)
		}
	}

	for idx, result := range results {
		switch {
		case !result.counts || result.outcome == held:
		case result.outcome != notChecked:
			add(&out.failed, claimed[idx].Name)
		default:
			add(&out.open, claimed[idx].Name)

			for _, owner := range result.owners {
				if libs[owner].outcome == notChecked {
					line, _, _ := strings.Cut(libs[owner].reason(), "\n")
					add(&out.reasons, line)
				}
			}
		}
	}

	return out
}

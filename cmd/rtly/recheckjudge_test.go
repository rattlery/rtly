package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/diff"
)

type shape struct {
	name, covers string
	needs        []int
	unprovable   bool
}

func shapes() []shape {
	return []shape{
		{name: "a::" + memorySafe, covers: "a", needs: []int{0}, unprovable: false},
		{name: "b::" + memorySafe, covers: "b", needs: []int{1}, unprovable: false},
		{name: memorySafe, covers: "a", needs: []int{0}, unprovable: false},
		{name: memorySafe, covers: "b", needs: []int{1}, unprovable: false},
		{name: memorySafe, covers: "", needs: []int{0, 1}, unprovable: false},
		{name: "a::sorted", covers: "", needs: []int{0, 1}, unprovable: false},
		{name: "b::" + memorySafe, covers: "a", needs: []int{0}, unprovable: true},
		{name: "a::" + memorySafe, covers: "b", needs: []int{1}, unprovable: true},
		{name: "c::" + memorySafe, covers: "c", needs: nil, unprovable: true},
		{name: "missing", covers: "", needs: []int{0, 1}, unprovable: true},
	}
}

func (s *shape) wants(libs []libraryRun) outcome {
	has := func(want outcome) bool {
		return slices.ContainsFunc(s.needs, func(at int) bool { return libs[at].outcome == want })
	}

	switch {
	case has(refused):
		return refused
	case has(notChecked):
		return notChecked
	case s.unprovable:
		return vanished
	default:
		return held
	}
}

func libraryIn(name, safety string, ended outcome) libraryRun {
	out := libraryRun{name: name, outcome: ended, statuses: nil, why: nil, tests: nil}

	if ended == notChecked {
		out.why = errBoom
	}

	if ended == held {
		out.statuses = []recheck.Status{
			proofOf(safety, name), proofOf(name+"::sorted", name+"::sorted"),
		}
	}

	return out
}

func proofOf(name, covers string) recheck.Status {
	return recheck.Status{
		Name: name, Status: "accepted", Says: "", Scope: "", Covers: covers, Statement: "",
	}
}

func provedClaim(name, covers string) claims.Property {
	return claims.Property{
		Name: name, Status: diff.StatusProved, Says: "", Scope: "", Covers: covers, Statement: "",
	}
}

func judgedRun(t *testing.T, claimed []claims.Property, libs []libraryRun) *reproduction {
	t.Helper()

	results, err := judge(claimed, libs)
	if err != nil {
		t.Fatal(err)
	}

	ran := new(reproduction)
	ran.libs, ran.results = libs, results

	return ran
}

func TestRecheckPassesOnlyWhatItsOwnLibraryProves(t *testing.T) {
	t.Parallel()

	states := []outcome{held, refused, notChecked}
	all := shapes()

	for _, first := range states {
		for _, second := range states {
			for _, prefixes := range [][]string{{"a::", "b::"}, {"", ""}} {
				libs := []libraryRun{
					libraryIn("a", prefixes[0]+memorySafe, first),
					libraryIn("b", prefixes[1]+memorySafe, second),
				}

				for one := range all {
					for two := range all {
						judgesPair(t, libs, []shape{all[one], all[two]})
					}
				}
			}
		}
	}
}

func exitFor(wants []outcome) int {
	switch {
	case slices.Contains(wants, refused), slices.Contains(wants, vanished):
		return exitRefused
	case slices.Contains(wants, notChecked):
		return exitCannotRun
	default:
		return exitOK
	}
}

func judgesPair(t *testing.T, libs []libraryRun, pair []shape) {
	t.Helper()

	file, verdict := new(claims.Claims), new(recheck.Verdict)
	wants := make([]outcome, 0, len(pair))

	for idx := range pair {
		file.Properties = append(file.Properties, provedClaim(pair[idx].name, pair[idx].covers))
		verdict.Properties = append(verdict.Properties, recheck.Property{
			Name: pair[idx].name, Proved: true,
		})
		wants = append(wants, pair[idx].wants(libs))
	}

	what := fmt.Sprintf("a %d, b %d, claims %+v", libs[0].outcome, libs[1].outcome, pair)
	ran := judgedRun(t, file.Properties, libs)

	for idx := range ran.results {
		if ran.results[idx].outcome != wants[idx] {
			t.Errorf("claim %d is %d, not %d: %s", idx, ran.results[idx].outcome, wants[idx], what)
		}
	}

	var out bytes.Buffer

	err := report(&out, file, ran, verdict)
	want := exitFor(wants)

	t.Log(what)
	says(t, out.String(), err, want)

	if strings.Contains(out.String(), "matches") != (want == exitOK) {
		t.Errorf("wrong on matching: %q", out.String())
	}

	if want == exitCannotRun && !strings.Contains(err.Error(), "did not build: boom") {
		t.Errorf("no reason in %v", err)
	}
}

func TestRecheckOnlyWarnsOfAnUnclaimedLibrary(t *testing.T) {
	t.Parallel()

	for _, ended := range []outcome{refused, notChecked} {
		safeA := "a::" + memorySafe
		libs := []libraryRun{libraryIn("a", safeA, held), libraryIn("b", "", ended)}
		ran := judgedRun(t, []claims.Property{provedClaim(safeA, "a")}, libs)

		var out bytes.Buffer

		sayShape(&out, new(claims.Claims), ran)

		if ran.results[0].outcome != held || !strings.Contains(out.String(), "library b") {
			t.Fatal(ran.results, out.String())
		}
	}
}

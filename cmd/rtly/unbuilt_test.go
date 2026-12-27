package main

import (
	"strings"
	"testing"

	"github.com/rattlery/core/recheck"
)

func TestInfoNamesAWholeUnprovedLibrary(t *testing.T) {
	t.Parallel()

	got := unprovedText([]string{"ml::*", "core::sort"})
	if got != "ml (whole library), core::sort" {
		t.Fatalf("unproved text: %q", got)
	}
}

func claimOf(name, covers string) string {
	return `{"name":"` + name + `","status":"proved","covers":"` + covers + `"}`
}

func twoOf(
	t *testing.T, mode, bAttrs string, claimed []string, verdict ...recheck.Property,
) (string, error) {
	t.Helper()

	return recheckFiles(t,
		`{"compiler_hash":"`+compilerHash+`","properties":[`+strings.Join(claimed, ",")+`]}`,
		map[string]string{
			"a/" + buildBazel: loadRules + "rattle_library(name = \"a\")\n",
			"b/" + buildBazel: loadRules + "rattle_library(name = \"b\"" + bAttrs + ")\n",
			fakeFile:          mode,
		},
		verdict...,
	)
}

const leftOutAttr = ", rustc_flags = [\"-x\"]"

func matchesNot(t *testing.T, out string) {
	t.Helper()

	if strings.Contains(out, "matches") {
		t.Errorf("says it matches: %q", out)
	}
}

func safeOf(lib string) string { return claimOf(lib+"::"+memorySafe, lib) }

func holds(lib string, proved bool) recheck.Property {
	return recheck.Property{Name: lib + "::" + memorySafe, Proved: proved}
}

func says(t *testing.T, out string, err error, code int, want ...string) {
	t.Helper()

	got := finish(cmdRecheck, err, exitRefused)
	if err == nil {
		got = exitOK
	}

	text := out
	if err != nil {
		text += err.Error()
	}

	for _, one := range want {
		if !strings.Contains(text, one) {
			t.Errorf("no %q in %q", one, text)
		}
	}

	if got != code {
		t.Errorf("exit %d, not %d: %v: %q", got, code, err, out)
	}
}

func readsProved(t *testing.T, out, name string) {
	t.Helper()

	if strings.Contains(out, name+": claimed proved, reproduced "+statusProof) {
		t.Errorf("%s reads proved: %q", name, out)
	}
}

func TestRecheckReportsARefusalBesideACrash(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := twoOf(t, "refuse //a:a\ncrash //b:b", "", []string{safeOf("a"), safeOf("b")},
		holds("a", false), holds("b", false))
	says(t, out, err, exitRefused, "did not reproduce here: a::"+memorySafe+"\n",
		"library b did not build", "b::"+memorySafe+": claimed proved, reproduced not checked")
	readsProved(t, out, "a::"+memorySafe)
	readsProved(t, out, "b::"+memorySafe)
}

func TestRecheckCannotRunWhenAClaimedLibraryCrashes(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := twoOf(t, "crash //b:b", "", []string{safeOf("a"), safeOf("b")},
		holds("a", true), holds("b", true))
	says(t, out, err, exitCannotRun, "library b", "out of memory")
	readsProved(t, out, "b::"+memorySafe)
}

func TestRecheckWarnsOfACrashInAnUnclaimedLibrary(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := twoOf(t, "crash //b:b", "", []string{safeOf("a")}, holds("a", true))
	says(t, out, err, exitOK, "library b did not build",
		"a::"+memorySafe+": claimed proved, reproduced "+statusProof)
}

//nolint:paralleltest // t.Chdir
func TestRecheckNamesTheLibraryThatPassedTheTimeLimit(t *testing.T) {
	out, err := twoOf(t, "hang //b:b", "", []string{safeOf("a"), safeOf("b")},
		holds("a", true), holds("b", true))
	says(t, out, err, exitCannotRun, "library b", "passed the time limit")
}

func TestRecheckSaysALeftOutLibraryIsNotChecked(t *testing.T) { //nolint:paralleltest // t.Chdir
	out, err := twoOf(t, "", leftOutAttr, []string{safeOf("a"), safeOf("b")},
		holds("a", true), holds("b", true))
	says(t, out, err, exitCannotRun, "warning: ", "rustc_flags", "1 claims not checked",
		"could not be checked here: b::"+memorySafe+"\n", "library b was left out",
		"a::"+memorySafe+": claimed proved, reproduced "+statusProof,
		"b::"+memorySafe+": claimed proved, reproduced not checked")
	matchesNot(t, out)
}

//nolint:paralleltest // t.Chdir
func TestRecheckDoesNotRefuseAClaimThatNamesNoLibrary(t *testing.T) {
	claimed := []string{claimOf(memorySafe, "")}
	old := recheck.Property{Name: memorySafe, Proved: true}

	out, err := twoOf(t, "", "", claimed, old)
	says(t, out, err, exitOK, memorySafe+": claimed proved, reproduced "+statusProof)

	out, err = twoOf(t, "", leftOutAttr, claimed, old)
	says(t, out, err, exitCannotRun, "library b was left out")
	matchesNot(t, out)

	out, err = twoOf(t, "refuse", "", claimed, old)
	says(t, out, err, exitRefused, "did not reproduce here")
}

type claimAs struct{ name, covers string }

type wronged struct {
	mode, attrs string
	claimed     []claimAs
	code        int
}

func wrongedClaims() map[string]wronged {
	const (
		ghost    = ")\n# rattle_library(name = \"ghost\""
		aRefused = "refuse //a:a"
	)

	safeA, safeB := claimAs{"a::" + memorySafe, "a"}, claimAs{"b::" + memorySafe, "b"}
	openA, openB := claimAs{safeA.name, ""}, claimAs{safeB.name, ""}
	unnamed := claimAs{memorySafe, ""}

	return map[string]wronged{
		"no covers":        {aRefused, "", []claimAs{openA, openB}, exitRefused},
		"unnamed":          {aRefused, leftOutAttr, []claimAs{unnamed}, exitRefused},
		"beside a comment": {aRefused, ghost, []claimAs{openA}, exitRefused},
		"shared name": {
			aRefused,
			leftOutAttr,
			[]claimAs{{memorySafe, "a"}, {memorySafe, "b"}},
			exitRefused,
		},
		"left out":     {"", leftOutAttr, []claimAs{safeB}, exitCannotRun},
		"vanished":     {"", "", []claimAs{{"missing", ""}}, exitRefused},
		"wrong prefix": {"", leftOutAttr, []claimAs{{safeB.name, "a"}}, exitRefused},
		"refused and killed": {
			aRefused + "\nkilled //b:b",
			"",
			[]claimAs{safeA, safeB},
			exitRefused,
		},
		"killed":              {"killed //b:b", "", []claimAs{safeA, safeB}, exitCannotRun},
		"only a comment more": {"", ghost, []claimAs{safeA, safeB}, exitOK},
	}
}

//nolint:paralleltest // t.Chdir
func TestRecheckNeverPassesARefusedOrUnbuiltClaim(t *testing.T) {
	for name, one := range wrongedClaims() {
		texts := make([]string, 0, len(one.claimed))
		props := make([]recheck.Property, 0, len(one.claimed))

		for _, claim := range one.claimed {
			texts = append(texts, claimOf(claim.name, claim.covers))
			props = append(props, recheck.Property{Name: claim.name, Proved: true})
		}

		out, err := twoOf(t, one.mode, one.attrs, texts, props...)
		t.Log(name)
		says(t, out, err, one.code)

		if one.code != exitOK {
			matchesNot(t, out)
		}
	}
}

func TestRecheckWarnsOfWhatTheClaimsLeaveOut(t *testing.T) { //nolint:paralleltest // t.Chdir
	const source = "#[total]\nfn good(n: u64) -> u64\n    requires { n <= 10 }\n" +
		"    ensures { n <= result }\n{ n }\nmod mem;\n"

	claimed := `{"compiler_hash":"` + compilerHash + `","properties":[` + claimOf("good", "") + `]}`
	out, err := recheckFiles(t, claimed, map[string]string{
		buildBazel:   loadRules + "rattle_library(name = \"lib\", unproved = [\"mem\"])\n",
		"src/lib.rt": source,
		"src/mem.rt": "fn other() {}\n",
	}, recheck.Property{Name: "good", Proved: true})
	says(t, out, err, exitOK, "warning: the source shows limits", "module mem is not proved",
		"matches Rattlery's verdict")
}

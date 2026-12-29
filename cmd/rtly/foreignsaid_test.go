package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestRecheckWordsAMissingForeignNoteAsASentence(t *testing.T) {
	t.Parallel()

	prop := claims.Property{
		Name: "lib::memory safe", Status: diff.StatusProved, Covers: "", Statement: "", Says: "",
		Scope: claims.ForeignScope,
	}
	shape := sourceShape{bundle: claims.Bundle{
		Libraries: nil, Properties: []claims.Property{prop}, Unproved: nil, Warnings: nil,
		Unchecked: nil, TestOnly: nil,
	}, declared: nil}

	prop.Scope = ""

	got := shape.unsaid(&claims.Claims{
		Rattlec: "", CompilerHash: "", Properties: []claims.Property{prop}, UnprovedModules: nil,
		Axioms: 0, Holes: 0, ContractShare: 0,
	})

	if !slices.Equal(got, []string{`the claim "memory safe" of lib assumes foreign code`}) {
		t.Error(got)
	}
}

func TestInfoShowsThatAClaimAssumesForeignCode(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Data: fetchtest.Tar(t), Claims: `{"properties":[` +
			`{"name":"memory safe","status":"proved","scope":"assumes foreign code"}]}`},
	})
	served.Package = `{"name":"github.com/acme/lib","versions":[{"version":"1.0.0"}]}`
	runHub(t, served)

	out := mustRun(t, "info", "github.com/acme/lib")

	if !strings.Contains(out, "\n  memory safe: assumes foreign code\n") {
		t.Error(out)
	}
}

func TestPublishNamesANewForeignNoteWithoutAskingForABiggerVersion(t *testing.T) {
	t.Parallel()

	got := weakerWarning("1.0.1", "1.0.0", []diff.Change{
		{Name: "safe", Text: "safe" + diff.NowForeign, Weaker: false, Moved: nil, Covers: ""},
	})
	if !slices.Equal(got, []string{
		"1.0.1 now says that safe assumes foreign code, which 1.0.0 did not say",
	}) {
		t.Error(got)
	}
}

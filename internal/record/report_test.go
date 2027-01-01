package record_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/record"
)

const (
	unfinished = "The newest check did not finish."
	moduleFile = "MODULE.bazel"
)

type forms struct {
	json, sarif string
}

func written(t *testing.T, proof *record.Proof) forms {
	t.Helper()

	asJSON, err := proof.JSON()
	if err != nil {
		t.Fatal(err)
	}

	asSARIF, err := proof.SARIF()
	if err != nil {
		t.Fatal(err)
	}

	return forms{json: string(asJSON), sarif: string(asSARIF)}
}

func holding(text string) *fstest.MapFile {
	file := new(fstest.MapFile)
	file.Data = []byte(text)

	return file
}

func unfinishedProof(files fstest.MapFS) *record.Proof {
	proof := new(record.Proof)
	proof.Project, proof.Within, proof.Said, proof.Fresh = files, "trial", "did not finish", true

	return proof
}

func TestACheckThatDidNotFinishIsPlacedAtALineThatDeclaresTheProject(t *testing.T) {
	t.Parallel()

	for _, one := range []struct {
		file, text, line string
	}{
		{file: moduleFile, text: "# a\nmodule(name = \"a\")\n", line: `"startLine": 2`},
		{file: "rattlery.json", text: "{\n\n  \"name\": \"a\"\n}\n", line: `"startLine": 3`},
	} {
		got := written(t, unfinishedProof(fstest.MapFS{
			one.file: holding(one.text),
		}))

		if !strings.Contains(got.json, unfinished) || !strings.Contains(got.sarif, unfinished) ||
			!strings.Contains(got.sarif, `"uri": "trial/`+one.file+`"`) ||
			!strings.Contains(got.sarif, one.line) {
			t.Error(got)
		}
	}
}

func TestAFindingWithNoTrueLineStaysOutOfSARIF(t *testing.T) {
	t.Parallel()

	proof := unfinishedProof(fstest.MapFS{
		"app/BUILD":       holding("# name = \"gone\"\nmade_by_a_macro()\n"),
		"lib/BUILD":       holding("x(name = \"old\")\n"),
		"lib/BUILD.bazel": holding("\nx(\n    name = \"old\",\n)\n"),
	})
	proof.Left = []string{"//app:gone (proved = False)", "//lib:old (proved = False)"}
	sarif := written(t, proof).sarif

	if strings.Contains(sarif, "gone") ||
		!strings.Contains(sarif, `"uri": "trial/lib/BUILD.bazel"`) ||
		!strings.Contains(sarif, `"startLine": 3`) {
		t.Error(sarif)
	}

	proof.Left = nil
	got := written(t, proof)

	if !strings.Contains(got.json, unfinished) || !strings.Contains(got.sarif, `"results": []`) {
		t.Error(got)
	}
}

func TestACheckCutOffAfterItsFindingsSaysItDidNotFinish(t *testing.T) {
	t.Parallel()

	proof := unfinishedProof(fstest.MapFS{moduleFile: holding("module(name = \"a\")\n")})
	proof.CutOff = true
	proof.Goals = []goals.Goal{{ //nolint:exhaustruct_v5 // only what the report shows
		Function: "low_half", Statement: "result ≤ 100", File: "src/lib.rt", Line: 6,
	}}

	got := written(t, proof)
	for _, text := range []string{got.json, got.sarif} {
		if !strings.Contains(text, unfinished) || !strings.Contains(text, "low_half") {
			t.Error(text)
		}
	}
}

func TestAnOpenGoalIsNotACheckThatDidNotFinish(t *testing.T) {
	t.Parallel()

	proof := unfinishedProof(fstest.MapFS{moduleFile: holding("module(name = \"a\")\n")})
	proof.Said = "1 open goal"
	proof.Goals = []goals.Goal{{ //nolint:exhaustruct_v5 // only what the report shows
		Function: "low_half", Statement: "result ≤ 100", File: "src/lib.rt", Line: 6,
	}}

	got := written(t, proof)
	for _, text := range []string{got.json, got.sarif} {
		if strings.Contains(text, unfinished) || !strings.Contains(text, "low_half") {
			t.Error(text)
		}
	}
}

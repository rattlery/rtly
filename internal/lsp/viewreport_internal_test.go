package lsp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/record"
)

const heldFile = "lib.rt"

type sarifRead struct {
	Version string         `json:"version"`
	Runs    []sarifReadRun `json:"runs"`
}

type sarifReadRun struct {
	Results []sarifReadResult `json:"results"`
}

type sarifReadResult struct {
	Rule      string          `json:"ruleId"`
	Locations []sarifReadSpot `json:"locations"`
}

type sarifReadSpot struct {
	Physical sarifReadPlace `json:"physicalLocation"`
}

type sarifReadPlace struct {
	Artifact sarifReadFile   `json:"artifactLocation"`
	Region   sarifReadRegion `json:"region"`
}

type sarifReadFile struct {
	URI string `json:"uri"`
}

type sarifReadRegion struct {
	StartLine int `json:"startLine"`
}

func reportFile(t *testing.T, root, name string) string {
	t.Helper()

	body, err := os.ReadFile( //nolint:gosec // a folder of the test
		filepath.Join(root, ".rtly", "report", name))
	if err != nil {
		t.Fatal(err)
	}

	return string(body)
}

func openRun(root string) *record.Run {
	return &record.Run{
		Took: time.Second, Digest: record.Digest(diskSources(root), diskBuild(root)),
		Report: goals.Report{
			Left: nil, Nothing: "",
			CheckTimes: nil,
			At:         time.Now(),
			Raw:        "",
			Tests:      nil,
			Targets:    []string{"//app:proofs"},
			Files:      nil,
			Complete:   true, CutOff: false,
			Errors: nil,
			Goals: []goals.Goal{{
				File: filepath.Join(root, heldFile), Function: "one", Name: "", Answer: "",
				Statement: "[x](command:run) `y`", Facts: nil, Example: nil,
				Mark: goals.Mark{Path: "", Hash: [32]byte{}, Offset: 0}, Line: 2, Column: 1,
			}},
		},
	}
}

// changedProject has an open goal, and since its check a changed contract in a protected file.
//
//nolint:thelper // it is the start of the test
func changedProject(t *testing.T) *reviewedProject {
	project := reviewedOf(t)
	project.run(t, project.found.report, "")

	got := reportFile(t, project.root, "report.md")
	if !strings.Contains(got, "No check is on record.") {
		t.Error("without a check:", got)
	}

	project.run(t, project.found.accept, "")
	project.run(t, project.found.protect, heldFile)
	project.found.keep(project.root, openRun(project.root))
	project.write(t, strings.Replace(heldSource, "== 1", ">= 1", 1))
	project.run(t, project.found.report, "")

	return project
}

//nolint:paralleltest // t.Setenv
func TestAProofReportForPeopleSaysWhatIsOpen(t *testing.T) {
	project := changedProject(t)
	text := reportFile(t, project.root, "report.md")

	for _, want := range []string{
		"1 open goal", "not known to have read the files as they are now",
		"`` [x](command:run) `y` ``", "statement changed, check it is not weaker",
		"## Protected files that changed",
	} {
		if !strings.Contains(text, want) {
			t.Error("no", want, "in", text)
		}
	}

	if strings.Contains(text, "proved") || strings.Contains(text, project.root) {
		t.Error("claims or local paths:", text)
	}
}

//nolint:paralleltest // t.Setenv
func TestAProofReportForCIIsSARIFWithPlacesInTheProject(t *testing.T) {
	project := changedProject(t)
	body := reportFile(t, project.root, "report.sarif")

	var sarif sarifRead

	err := json.Unmarshal([]byte(body), &sarif)
	if err != nil {
		t.Fatal(err)
	}

	results := sarif.Runs[0].Results
	rules := make([]string, 0, len(results))

	for _, result := range results {
		rules = append(rules, result.Rule)

		for _, place := range result.Locations {
			at := place.Physical
			if at.Artifact.URI != heldFile || at.Region.StartLine < 1 {
				t.Error("place:", place)
			}
		}
	}

	want := "open-goal contract-may-be-weaker protected-file-changed"
	if sarif.Version != "2.1.0" || strings.Join(rules, " ") != want {
		t.Error(sarif.Version, rules)
	}

	sample := os.Getenv("RTLY_SARIF_SAMPLE")
	if sample != "" {
		err = os.WriteFile(sample, []byte(body), 0o600) //nolint:gosec // asked for by name
		if err != nil {
			t.Fatal(err)
		}
	}
}

//nolint:paralleltest // t.Setenv
func TestAProofReportOfACutOffCheckSaysItDidNotFinish(t *testing.T) {
	project := reviewedOf(t)
	declared := filepath.Join(project.root, "MODULE.bazel")

	err := os.WriteFile(declared, []byte("module(name = \"a\")\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	run := openRun(project.root)
	run.Report.Complete, run.Report.CutOff = false, true

	said, err := json.Marshal(run.Report.Printed()) //nolint:musttag // rtly reads its own report
	if err != nil {
		t.Fatal(err)
	}

	run.Report = emptyReport()

	err = readReport(said, &run.Report)
	if err != nil {
		t.Fatal(err)
	}

	project.found.keep(project.root, run)
	project.run(t, project.found.report, "")

	got := reportFile(t, project.root, "report.sarif")
	if !strings.Contains(got, "The newest check did not finish.") {
		t.Error(got)
	}
}

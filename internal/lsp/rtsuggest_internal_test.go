package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/record"
)

const (
	asking = "pub fn cap_total(x: u32) -> u32\n    ensures { result <= limit_of(x) }\n{\n    x\n}\n" +
		"\npub fn limit_of(x: u32) -> u32\n    ensures { result <= 10 }\n{\n    x\n}\n"
	shelved = "pub fn halve(x: u32) -> u32\n    ensures { result <= limit_of(x) / 2 }\n{\n    x\n}\n" +
		"\npub fn unrelated(y: u32) -> u32\n    ensures { result == y }\n{\n    y\n}\n"
)

//nolint:paralleltest // t.Setenv
func TestAnOpenGoalIsOfferedWhatStatesItsWordsInTheProjectAndItsPackages(t *testing.T) {
	project := reviewedOf(t)
	row := lock.Package{
		Name: "github.com/acme/bounds", Version: "1.0.0", SHA256: strings.Repeat("0", 64),
		Publisher: "", Signed: "", Module: "", Index: 0, Direct: true,
	}
	folder := graph.Folder(project.root, row.Name, row.Version)

	noFault(t, os.MkdirAll(folder, 0o700))
	noFault(t, os.WriteFile(filepath.Join(folder, "lib.rt"), []byte(shelved), 0o600))
	noFault(t, lock.Write(project.root, lock.File{Packages: []lock.Package{row}}))
	project.write(t, asking)
	wants(t, recordPage(t, project.found, project.uri), "Help for open goals | "+noOpenGoal)

	report := emptyReport()
	report.At = time.Now()
	report.Goals = []goals.Goal{
		{
			File:      heldFile,
			Function:  "cap_total",
			Name:      "",
			Statement: "result <= limit_of x",
			Answer:    "",
			Facts:     nil,
			Example:   nil,
			Mark:      goals.Mark{Path: "", Hash: [32]byte{}, Offset: 0},
			Line:      2,
			Column:    1,
		},
	}
	noFault(t, record.Of(project.root).Keep(&record.Run{Report: report, Took: 0, Digest: ""}))
	wants(t, recordPage(t, project.found, project.uri), "Help for open goals | 1 open goal")

	page, err := project.found.view(t.Context(), ViewAsk{
		ID: viewRecord, URI: project.uri, Node: nodeSuggest, Position: nil,
	})
	noFault(t, err)

	got := shownNodes(page.Nodes, "")
	wants(t, got, "limit_of (this project) | ensures { result <= 10 }",
		"halve (github.com/acme/bounds 1.0.0) | ensures { result <= limit_of(x) / 2 }")

	if strings.Contains(got, "unrelated") || strings.Contains(got, "cap_total (") {
		t.Error("offered what does not help:", got)
	}
}

func noFault(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

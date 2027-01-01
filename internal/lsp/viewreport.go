package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/record"
)

const (
	commandReport      = "rattlery.server.proofReport"
	methodShowDocument = "window/showDocument"
	nodeProof          = "proof-report"
	reportDir          = ".rtly/report"
	reportPerm         = 0o644
	reportDirPerm      = 0o755
	searchedRuns       = 200
)

// WriteReport writes the proof report on a check that has just read the project at root, and gives
// the files written.
func WriteReport(root string, check *goals.Report) ([]string, error) {
	sources := diskSources(root)
	run := record.Run{Digest: record.Digest(sources, diskBuild(root)), Report: *check, Took: 0}

	proof, err := proofOf(root, sources, []record.Run{run})
	if err != nil {
		return nil, err
	}

	return writeProof(root, proof)
}

// proof gathers what is known of the project, without starting any program.
func (r *recorder) proof(ctx context.Context, root string) (*record.Proof, error) {
	runs, _, err := record.Of(root).History(0, searchedRuns)
	if err != nil {
		return nil, err //nolint:wrapcheck // it says what it could not read
	}

	return proofOf(root, r.sourcesNow(ctx, root), runs)
}

func proofOf(root string, sources map[string]string, runs []record.Run) (*record.Proof, error) {
	var err error

	state := record.Read(sources)
	out := &record.Proof{
		Within:    record.Within(root),
		Project:   os.DirFS(root),
		Made:      time.Now(),
		Checked:   time.Time{},
		Accepted:  time.Time{},
		Said:      "",
		Fresh:     false,
		Complete:  false,
		CutOff:    false,
		Nothing:   false,
		Left:      nil,
		Goals:     nil,
		Errors:    nil,
		Targets:   nil,
		Tests:     nil,
		Changes:   nil,
		Trusted:   state.Trusted,
		Protected: nil,
	}

	checkRead(out, root, runs, record.Digest(sources, diskBuild(root)))

	out.Changes, out.Accepted, err = differencesIn(root, sources)
	if err != nil {
		return nil, err
	}

	files, err := protectedFiles(root)
	if err != nil {
		return nil, err
	}

	for _, name := range slices.Sorted(maps.Keys(files)) {
		if text, there := sources[name]; !there || record.Sum(text) != files[name] {
			out.Protected = append(out.Protected, name)
		}
	}

	return out, nil
}

// checkRead takes the newest check and the newest test run into the report.
func checkRead(out *record.Proof, root string, runs []record.Run, digest string) {
	// Paths of this machine have no place in a report that is shared.
	short := strings.NewReplacer(root+string(filepath.Separator), "", root+"/", "")

	for index := range runs {
		report := &runs[index].Report

		switch {
		case len(report.Tests) > 0 && out.Tests == nil:
			out.Tests = report.Tests
		case len(report.Tests) == 0 && out.Said == "":
			out.Said, out.Checked = outcome(report), report.At
			out.Fresh = runs[index].Digest == digest
			takeUnchecked(out, report)
			out.Targets = report.Targets

			for index := range report.Goals {
				goal := report.Goals[index]
				goal.File = short.Replace(below(root, goal.File))
				goal.Statement = short.Replace(goal.Statement)
				out.Goals = append(out.Goals, goal)
			}

			for _, one := range report.Errors {
				one.File = short.Replace(below(root, one.File))
				one.Text = short.Replace(one.Text)
				out.Errors = append(out.Errors, one)
			}
		default:
		}
	}
}

// takeUnchecked takes over what the check left out, with which it is not complete.
func takeUnchecked(out *record.Proof, report *goals.Report) {
	out.Nothing, out.Left, out.CutOff = report.Nothing != "", report.Left, report.CutOff
	out.Complete = report.Complete && !out.Nothing && len(out.Left) == 0
}

// report writes the proof report into the project, in all three forms, and shows the one to read.
func (r *recorder) report(ctx context.Context, raw json.RawMessage) (any, error) {
	_, root, err := r.asked(raw)
	if err != nil {
		return nil, err
	}

	files, err := r.writeReport(ctx, root)
	if err != nil {
		return nil, &Error{Code: codeInternal, Message: err.Error()}
	}

	r.server.send(showRequest{
		JSONRPC: jsonRPC, ID: "rtly-report", Method: methodShowDocument,
		Params: shownDocument{URI: fileURI(files[0]), External: false},
	})

	return map[string][]string{"files": files}, nil
}

func (r *recorder) writeReport(ctx context.Context, root string) ([]string, error) {
	proof, err := r.proof(ctx, root)
	if err != nil {
		return nil, err
	}

	return writeProof(root, proof)
}

func writeProof(root string, proof *record.Proof) ([]string, error) {
	asJSON, err := proof.JSON()
	if err != nil {
		return nil, err //nolint:wrapcheck // it says what failed
	}

	asSARIF, err := proof.SARIF()
	if err != nil {
		return nil, err //nolint:wrapcheck // it says what failed
	}

	// A link inside the project cannot take a write outside it.
	project, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("write the report: %w", err)
	}

	defer func() { _ = project.Close() }() //nolint:errcheck // nothing was written through it

	err = project.MkdirAll(reportDir, reportDirPerm)
	if err != nil {
		return nil, fmt.Errorf("write the report: %w", err)
	}

	var written []string

	for _, one := range []struct {
		name string
		body []byte
	}{{"report.md", proof.Markdown()}, {"report.json", asJSON}, {"report.sarif", asSARIF}} {
		name := reportDir + "/" + one.name

		err = project.WriteFile(name, one.body, reportPerm)
		if err != nil {
			return nil, fmt.Errorf("write the report: %w", err)
		}

		written = append(written, filepath.Join(root, filepath.FromSlash(name)))
	}

	return written, nil
}

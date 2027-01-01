package record

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/goals"
)

// Proof is what a proof report is made from. All paths in it are below the project.
type Proof struct {
	// Within is the project's folder below its repository, which SARIF paths start from.
	Within string
	// Project is the project's folder, in which SARIF finds lines for findings that name no file.
	Project                 fs.FS
	Made, Checked, Accepted time.Time
	// Said is what the compiler said of the newest check, and empty where none is on record.
	Said    string
	Goals   []goals.Goal
	Errors  []goals.Problem
	Targets []string
	// Left names the targets that were not checked, each with why.
	Left      []string
	Tests     []goals.Test
	Changes   []Difference
	Trusted   []Trusted
	Protected []string
	// Fresh says that the files are those the check read.
	Fresh, Complete bool
	CutOff          bool
	// Nothing says that no proof at all was checked.
	Nothing bool
}

// The rules of a finding.
const (
	ruleNoCheck   = "not-checked"
	ruleGoal      = "open-goal"
	ruleError     = "error"
	ruleWeaker    = "contract-may-be-weaker"
	ruleChange    = "changed-since-review"
	ruleProtected = "protected-file-changed"

	levelError   = "error"
	levelWarning = "warning"
	levelNote    = "note"

	leftWords = "Not checked: "
)

type finding struct {
	Rule  string `json:"rule"`
	Level string `json:"level"`
	Text  string `json:"text"`
	File  string `json:"file,omitempty"`
	Line  int    `json:"line,omitempty"`
}

func ruleText(rule string) string {
	switch rule {
	case ruleGoal:
		return "A goal is open"
	case ruleError:
		return "The compiler reported an error"
	case ruleWeaker:
		return "A contract was dropped or changed, check it is not weaker"
	case ruleChange:
		return "A contract, axiom or hole changed since the reviewed state"
	case ruleProtected:
		return "A protected file changed"
	default:
		return "No complete check of these files is on record"
	}
}

// checkFindings says what the check behind the report did not cover.
func checkFindings(proof *Proof, add func(rule, level, text, file string, line int)) {
	switch {
	case proof.Said == "":
		add(ruleNoCheck, levelWarning, "No check is on record.", "", 0)
	case !proof.Fresh:
		add(ruleNoCheck, levelWarning,
			"The newest check is not known to have read the files as they are now.", "", 0)
	case proof.Nothing && len(proof.Left) == 0:
		add(ruleNoCheck, levelWarning, "Nothing was checked.", "", 0)
	case !proof.Complete && (proof.CutOff || len(proof.Left)+len(proof.Goals)+len(proof.Errors) == 0):
		add(ruleNoCheck, levelWarning, "The newest check did not finish.", "", 0)
	default:
	}

	for _, one := range proof.Left {
		add(ruleNoCheck, levelWarning, leftWords+one, "", 0)
	}
}

func findingsOf(proof *Proof) []finding {
	out := []finding{}
	add := func(rule, level, text, file string, line int) {
		out = append(out, finding{Rule: rule, Level: level, Text: text, File: file, Line: line})
	}

	checkFindings(proof, add)

	for index := range proof.Errors {
		one := &proof.Errors[index]
		add(ruleError, levelError, one.Text, one.File, one.Line)
	}

	for index := range proof.Goals {
		one := &proof.Goals[index]
		add(ruleGoal, levelWarning, one.Function+": "+one.Statement, one.File, one.Line)
	}

	for _, one := range proof.Changes {
		rule, level := ruleChange, levelNote
		if one.Weaker {
			rule, level = ruleWeaker, levelWarning
		}

		add(rule, level, one.Text, one.File, one.Line)
	}

	for _, name := range proof.Protected {
		add(ruleProtected, levelWarning, name+" changed since it was protected.", name, 1)
	}

	return out
}

// quoted is text that may come from strangers, as one Markdown code span that nothing leaves.
func codeSpan(text string) string {
	text = strings.Join(strings.Fields(text), " ")

	fence := "`"
	for strings.Contains(text, fence) {
		fence += "`"
	}

	return fence + " " + text + " " + fence
}

// Markdown is the report for people.
func (p *Proof) Markdown() []byte {
	var out strings.Builder

	line := func(format string, values ...any) { _, _ = fmt.Fprintf(&out, format+"\n", values...) }

	line("# Proof report\n\nMade %s.\n\n## Check\n", p.Made.Format(time.RFC3339))

	switch {
	case p.Said == "":
		line("No check is on record.")
	case p.Fresh:
		line("The compiler's check of %s: %s.", p.Checked.Format(time.RFC3339), p.Said)
	default:
		line("The compiler's check of %s: %s. "+
			"It is not known to have read the files as they are now.",
			p.Checked.Format(time.RFC3339), p.Said)
	}

	for _, target := range p.Targets {
		line("- %s", codeSpan(target))
	}

	if len(p.Left) > 0 {
		line("\n## Not checked\n")
	}

	for _, target := range p.Left {
		line("- %s", codeSpan(target))
	}

	writeOpen(p, line)
	writeReview(p, line)

	return []byte(out.String())
}

func writeOpen(proof *Proof, line func(string, ...any)) {
	if len(proof.Goals)+len(proof.Errors) > 0 {
		line("\n## Open\n")
	}

	for index := range proof.Errors {
		one := &proof.Errors[index]
		line("- error at %s: %s", codeSpan(fmt.Sprintf("%s:%d", one.File, one.Line)),
			codeSpan(one.Text))
	}

	for index := range proof.Goals {
		one := &proof.Goals[index]
		line("- goal in %s at %s: %s", codeSpan(one.Function),
			codeSpan(fmt.Sprintf("%s:%d", one.File, one.Line)), codeSpan(one.Statement))
	}

	if len(proof.Tests) > 0 {
		line("\n## Tests\n")
	}

	for _, one := range proof.Tests {
		said := "failed"
		if one.State == goals.Checked {
			said = "passed"
		}

		line("- %s: %s", codeSpan(one.Target), said)
	}
}

func writeReview(proof *Proof, line func(string, ...any)) {
	if !proof.Accepted.IsZero() {
		line("\n## Since the reviewed state\n")
	}

	switch {
	case proof.Accepted.IsZero():
	case len(proof.Changes) == 0:
		line("Accepted %s. No contract, axiom or hole changed since.",
			proof.Accepted.Format(time.RFC3339))
	default:
		line("Accepted %s.\n", proof.Accepted.Format(time.RFC3339))
	}

	for _, one := range proof.Changes {
		line("- %s", codeSpan(one.Text))
	}

	if len(proof.Trusted) > 0 {
		line("\n## Taken without proof\n\nThe files state these.\n")
	}

	for _, one := range proof.Trusted {
		line("- %s %s in %s: %s", one.Kind, codeSpan(one.Name),
			codeSpan(fmt.Sprintf("%s:%d", one.File, one.Line)), codeSpan(one.Shown))
	}

	if len(proof.Protected) > 0 {
		line("\n## Protected files that changed\n")
	}

	for _, name := range proof.Protected {
		line("- %s", codeSpan(name))
	}
}

// JSON is the report for programs.
func (p *Proof) JSON() ([]byte, error) {
	type trusted struct {
		Kind      string `json:"kind"`
		Name      string `json:"name"`
		Statement string `json:"statement"`
		File      string `json:"file"`
		Line      int    `json:"line"`
	}

	stated := make([]trusted, 0, len(p.Trusted))
	for _, one := range p.Trusted {
		stated = append(stated, trusted{
			Kind: one.Kind, Name: one.Name, Statement: one.Shown, File: one.File, Line: one.Line,
		})
	}

	checked := ""
	if !p.Checked.IsZero() {
		checked = p.Checked.Format(time.RFC3339)
	}

	return indented(map[string]any{
		"made": p.Made.Format(time.RFC3339), "checked": checked, "compiler": p.Said,
		"filesUnchanged": p.Fresh, "complete": p.Complete,
		"targets": slices.Concat([]string{}, p.Targets), "findings": findingsOf(p),
		"trusted": stated,
	})
}

type sarifText struct {
	Text string `json:"text"`
}

type sarifRule struct {
	ID    string    `json:"id"`
	Short sarifText `json:"shortDescription"`
}

type sarifArtifact struct {
	URI  string `json:"uri"`
	Base string `json:"uriBaseId"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
}

type sarifPhysical struct {
	Artifact sarifArtifact `json:"artifactLocation"`
	Region   sarifRegion   `json:"region"`
}

type sarifLocation struct {
	Physical sarifPhysical `json:"physicalLocation"`
}

type sarifResult struct {
	Rule      string          `json:"ruleId"`
	Level     string          `json:"level"`
	Message   sarifText       `json:"message"`
	Locations []sarifLocation `json:"locations"`
}

// Within gives root's folder below the repository it is in, with slashes, and "" outside one.
func Within(root string) string {
	for dir := root; ; dir = filepath.Dir(dir) {
		_, err := os.Stat(filepath.Join(dir, ".git"))
		if err == nil {
			below, err := filepath.Rel(dir, root)
			if err != nil || below == "." {
				return ""
			}

			return filepath.ToSlash(below)
		}

		if dir == filepath.Dir(dir) {
			return ""
		}
	}
}

// SARIF is the report for CI, in version 2.1.0 of the format.
func (p *Proof) SARIF() ([]byte, error) {
	found := findingsOf(p)
	rules, results := []sarifRule{}, make([]sarifResult, 0, len(found))

	for _, one := range found {
		where := spot{file: one.File, line: one.Line}
		if where.file == "" {
			where = p.place(one.Text)
		}

		// GitHub code scanning shows no result without a location.
		if where.file == "" {
			continue
		}

		rule := sarifRule{ID: one.Rule, Short: sarifText{Text: ruleText(one.Rule)}}
		if !slices.Contains(rules, rule) {
			rules = append(rules, rule)
		}

		file := new(url.URL)
		file.Path = where.file

		if !path.IsAbs(where.file) && !filepath.IsAbs(where.file) {
			file.Path = path.Join(p.Within, where.file)
		}

		results = append(results, sarifResult{
			Rule: one.Rule, Level: one.Level, Message: sarifText{Text: one.Text},
			Locations: []sarifLocation{{Physical: sarifPhysical{
				Artifact: sarifArtifact{URI: file.String(), Base: "%SRCROOT%"},
				Region:   sarifRegion{StartLine: max(1, where.line)},
			}}},
		})
	}

	return indented(map[string]any{
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"version": "2.1.0",
		"runs": []any{map[string]any{
			"tool": map[string]any{"driver": map[string]any{
				"name": "rtly", "informationUri": "https://rattlery.dev", "rules": rules,
			}},
			"results": results,
		}},
	})
}

func indented(value any) ([]byte, error) {
	out, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("write the report: %w", err)
	}

	return append(out, '\n'), nil
}

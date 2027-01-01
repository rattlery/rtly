package goals

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
)

// FoundationMarker is the file at the root of a project that cargo rattle builds.
const FoundationMarker = "Rattle.json"

// FoundationRoot is the folder of the cargo rattle project that holds dir. A Bazel project that is
// nearer wins.
func FoundationRoot(dir string) (string, bool) {
	for {
		if bazel.IsProject(dir) {
			return "", false
		}

		info, err := os.Stat(filepath.Join(dir, FoundationMarker))
		if err == nil && info.Mode().IsRegular() {
			return dir, true
		}

		if dir == filepath.Dir(dir) {
			return "", false
		}

		dir = filepath.Dir(dir)
	}
}

// The version of the messages that is read here, and the longest line of them.
const (
	messageVersion = 1
	maxMessage     = 16 << 20
)

// ErrNoVerdict is a run that did not get to say how it ended.
var ErrNoVerdict = errors.New("cargo rattle did not finish its run")

var errVersion = errors.New("cargo rattle speaks a version of its messages that rtly does not know")

type message struct {
	Reason      string   `json:"reason"`
	Severity    string   `json:"severity"`
	Code        string   `json:"code"`
	Declaration string   `json:"declaration"`
	Name        string   `json:"name"`
	Text        string   `json:"message"`
	File        string   `json:"file"`
	Rendered    string   `json:"rendered"`
	Verdict     string   `json:"verdict"`
	Facts       []fact   `json:"facts"`
	Paste       []paste  `json:"paste"`
	Broken      *broken  `json:"broken_by"` //nolint:tagliatelle // cargo rattle's name
	Assumed     []string `json:"assumed"`
	Version     int      `json:"version"`
	Line        int      `json:"line"`
	Column      int      `json:"column"`
}

type fact struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

type paste struct {
	Purpose string `json:"purpose"`
	Text    string `json:"text"`
}

type broken struct {
	Ran    *ranValues    `json:"ran"`
	Values []brokenValue `json:"values"`
}

type brokenValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type ranValues struct {
	Holds *bool `json:"holds"`
}

// Foundation reads what cargo rattle prove --message-format json printed. The report is complete
// only where it says that everything is proved.
func Foundation(out []byte) (Report, error) {
	report := Report{ //nolint:exhaustruct_v5 // filled as the lines are read
		Targets: []string{"//..."},
	}
	lines := bufio.NewScanner(bytes.NewReader(out))
	lines.Buffer(nil, maxMessage)

	var said []string

	ended := false

	for lines.Scan() {
		var one message

		if json.Unmarshal(lines.Bytes(), &one) != nil || one.Reason == "" {
			continue
		}

		if one.Version != messageVersion {
			return report, errVersion
		}

		if one.Reason == "prove-finished" {
			ended = true
		}

		err := one.add(&report, &said)
		if err != nil {
			report.CutOff = true

			return report, err
		}
	}

	report.Raw = strings.Join(said, "")

	if !ended {
		report.CutOff = true

		return report, ErrNoVerdict
	}

	return report, nil
}

func (m *message) add(report *Report, said *[]string) error {
	switch m.Reason {
	case "goal":
		report.Goals = append(report.Goals, m.goal())
	case "error":
		report.Errors = keepError(report.Errors, m)
	case "prove-finished":
		report.Complete = m.Verdict == "proved"
		*said = append(*said, "cargo rattle: "+m.Verdict+"\n")

		if len(m.Assumed) > 0 {
			*said = append(*said, "up to the contracts of "+strings.Join(m.Assumed, ", ")+"\n")
		}

		if m.Verdict == "failed" {
			return fmt.Errorf("%w: %s", ErrNoVerdict, m.Text)
		}
	default:
	}

	if m.Rendered != "" {
		*said = append(*said, m.Rendered+"\n")
	}

	return nil
}

func keepError(found []Problem, one *message) []Problem {
	if one.Severity != "error" {
		return found
	}

	return append(found, Problem{
		File: one.File, Code: one.Code, Text: one.Text, Line: one.Line, Column: one.Column,
	})
}

func (m *message) goal() Goal {
	goal := Goal{ //nolint:exhaustruct_v5 // the mark is set from the source
		File: m.File, Function: m.Declaration, Name: m.Name, Statement: m.Text,
		Line: m.Line, Column: m.Column,
	}

	for _, one := range m.Facts {
		goal.Facts = append(goal.Facts, one.Name+" : "+one.Text)
	}

	for _, one := range m.Paste {
		if one.Purpose == "answer" {
			goal.Answer += one.Text
		}
	}

	// Only a run shows that a goal breaks, not values that merely fit what is known.
	if m.Broken != nil && m.Broken.Ran != nil && m.Broken.Ran.Holds != nil && !*m.Broken.Ran.Holds {
		for _, one := range m.Broken.Values {
			goal.Example = append(goal.Example, Value{Name: one.Name, Text: one.Value})
		}
	}

	return goal
}

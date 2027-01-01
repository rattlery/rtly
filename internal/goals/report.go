package goals

import "time"

type Problem struct {
	File, Code, Text string
	Line, Column     int
}

type Test struct {
	Target, Name, Output string
	Took                 time.Duration
	State                State
}

type Report struct {
	At time.Time
	// CheckTimes holds only targets whose check Bazel ran in this build and timed.
	CheckTimes map[string]time.Duration `json:",omitempty"` //nolint:tagliatelle // as its siblings
	Raw        string
	// Nothing says in words that no proof was checked, and is empty where one was.
	Nothing string `json:",omitempty"` //nolint:tagliatelle // as its siblings
	Goals   []Goal
	Errors  []Problem
	Tests   []Test
	Targets []string
	// Files is set where the run built less than whole packages, and lists what it checked.
	Files []string
	// Left names the targets whose proofs the run did not check, each with why.
	Left     []string `json:",omitempty"` //nolint:tagliatelle // as its siblings
	Complete bool
	CutOff   bool `json:",omitempty"` //nolint:tagliatelle // as its siblings
}

// Printed is the report as --json shows it: complete only where every proof was checked.
func (r *Report) Printed() *Report {
	out := *r
	out.Complete = r.Complete && r.Nothing == "" && len(r.Left) == 0
	out.CutOff = false

	return &out
}

// Finished undoes Printed, so that Complete says again that the run finished, as the marks need.
func (r *Report) Finished() {
	r.Complete = r.Complete || r.Nothing != "" || len(r.Left) > 0
}

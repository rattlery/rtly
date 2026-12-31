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
	At      time.Time
	Raw     string
	Goals   []Goal
	Errors  []Problem
	Tests   []Test
	Targets []string
	// Files is set where the run built less than whole packages, and lists what it checked.
	Files    []string
	Complete bool
}

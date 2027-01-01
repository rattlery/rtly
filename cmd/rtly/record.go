package main

import (
	"cmp"
	"encoding/json"
	"os"
	"slices"
	"time"
)

// buildRecord is what Bazel's build event file says it built and tested.
type buildRecord struct {
	built                  map[string]bool
	passed, flaky, skipped []string
	checks                 []checkRun
	read                   bool
}

type checkRun struct {
	start, end time.Time
	label      string
}

type buildEvent struct {
	ID          eventID      `json:"id"`
	Completed   *builtTarget `json:"completed"`
	Aborted     *abortion    `json:"aborted"`
	TestSummary *testSummary `json:"testSummary"`
	Action      *ranAction   `json:"action"`
}

type eventID struct {
	TargetCompleted *eventLabel `json:"targetCompleted"`
	TestSummary     *eventLabel `json:"testSummary"`
	ActionCompleted *eventLabel `json:"actionCompleted"`
}

type eventLabel struct {
	Label string `json:"label"`
}

type builtTarget struct {
	Success bool `json:"success"`
}

type abortion struct {
	Reason string `json:"reason"`
}

type ranAction struct {
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`
	Type      string    `json:"type"`
}

type testSummary struct {
	OverallStatus string `json:"overallStatus"`
}

// readRecord gives an empty record where the file is missing or cut off, so nothing counts.
func readRecord(path string) buildRecord {
	got := buildRecord{
		built: map[string]bool{}, passed: nil, flaky: nil, skipped: nil,
		checks: nil, read: false,
	}

	file, err := os.Open(path) //nolint:gosec // the file rtly made for Bazel
	if err != nil {
		return got
	}

	defer file.Close() //nolint:errcheck // read only

	events := json.NewDecoder(file)

	for events.More() {
		var next buildEvent

		if events.Decode(&next) != nil {
			break
		}

		got.read = true
		got.add(&next)
	}

	return got
}

func (r *buildRecord) add(event *buildEvent) {
	target, test := event.ID.TargetCompleted, event.ID.TestSummary
	r.ran(event.ID.ActionCompleted, event.Action)

	switch {
	case target != nil && event.Completed != nil && event.Completed.Success:
		r.built[target.Label] = true
	case target != nil && event.Aborted != nil && event.Aborted.Reason == "SKIPPED":
		r.skipped = append(r.skipped, target.Label)
	case test != nil && event.TestSummary != nil:
		r.tested(test.Label, event.TestSummary.OverallStatus)
	default:
	}
}

func (r *buildRecord) ran(target *eventLabel, action *ranAction) {
	if target == nil || action == nil {
		return
	}

	switch action.Type {
	case "RattleContracts", "RattleTheorem", "RattleTyping", "RattleVerdict":
		if !action.StartTime.IsZero() && action.EndTime.After(action.StartTime) {
			r.checks = append(r.checks,
				checkRun{label: target.Label, start: action.StartTime, end: action.EndTime})
		}
	default:
	}
}

// checkTimes adds up the checks of each target that ran after since. A disk or remote cache
// hit repeats the times of the build that filled the cache, and an action cache hit has none.
func (r *buildRecord) checkTimes(since time.Time, targets []string) map[string]time.Duration {
	took := map[string]time.Duration{}

	for _, one := range r.checks {
		if !one.start.Before(since) && slices.Contains(targets, one.label) {
			took[one.label] += one.end.Sub(one.start)
		}
	}

	return took
}

func (r *buildRecord) tested(label, status string) {
	switch status {
	case "PASSED":
		r.passed = append(r.passed, label)
	case "FLAKY":
		r.passed = append(r.passed, label)
		r.flaky = append(r.flaky, label)
	case "FAILED", "TIMEOUT":
	default:
		r.skipped = append(r.skipped, label)
	}
}

// within counts a proof only for a target that Bazel says it built.
func (p proofSet) within(got *buildRecord) proofSet {
	switch {
	case p.unknown != nil:
		return p
	case !got.read && len(p.checked) > 0:
		return unsure(untold("Bazel left no record of what it built"), "Run rtly check again")
	}

	p.left = slices.Clone(p.left)

	for _, name := range p.checked {
		if !got.built[name] {
			p.left = append(p.left, name+" ("+cmp.Or(p.why[name], "Bazel did not build it")+")")
		}
	}

	p.checked = slices.DeleteFunc(slices.Clone(p.checked), func(name string) bool {
		return !got.built[name]
	})

	return p
}

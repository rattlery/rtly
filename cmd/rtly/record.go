package main

import (
	"encoding/json"
	"os"
	"slices"
)

// buildRecord is what Bazel's build event file says it built and tested.
type buildRecord struct {
	built                  map[string]bool
	passed, flaky, skipped []string
}

type buildEvent struct {
	ID          eventID      `json:"id"`
	Completed   *builtTarget `json:"completed"`
	Aborted     *abortion    `json:"aborted"`
	TestSummary *testSummary `json:"testSummary"`
}

type eventID struct {
	TargetCompleted *eventLabel `json:"targetCompleted"`
	TestSummary     *eventLabel `json:"testSummary"`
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

type testSummary struct {
	OverallStatus string `json:"overallStatus"`
}

// readRecord gives an empty record where the file is missing or cut off, so nothing counts.
func readRecord(path string) buildRecord {
	got := buildRecord{built: map[string]bool{}, passed: nil, flaky: nil, skipped: nil}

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

		got.add(&next)
	}

	return got
}

func (r *buildRecord) add(event *buildEvent) {
	target, test := event.ID.TargetCompleted, event.ID.TestSummary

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
	case p.unknown != "":
		return p
	case len(got.built) == 0 && len(p.checked) > 0:
		p.unknown = "Bazel left no record of what it built"

		return p
	}

	p.left = slices.Clone(p.left)

	for _, name := range p.checked {
		if !got.built[name] {
			p.left = append(p.left, name+" (Bazel did not build it)")
		}
	}

	p.checked = slices.DeleteFunc(slices.Clone(p.checked), func(name string) bool {
		return !got.built[name]
	})

	return p
}

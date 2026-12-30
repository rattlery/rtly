package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// proofs says which Rattle crates a finished build proved.
type proofSet struct {
	why map[string]string
	// files are the sources of each crate.
	files         map[string][]string
	unknown       *doubt
	checked, left []string
}

// doubt is why the proofs checked are not known, and what to do about it.
type doubt struct {
	said, next string
}

type ruleQueried struct {
	Rule ruleSetUp `json:"rule"`
}

type ruleSetUp struct {
	Name      string          `json:"name"`
	Attribute []ruleAttribute `json:"attribute"`
}

type ruleAttribute struct {
	Name            string   `json:"name"`
	StringValue     string   `json:"stringValue"`
	StringListValue []string `json:"stringListValue"`
	BooleanValue    bool     `json:"booleanValue"`
}

// askProofs reads from Bazel how the crates it was asked to build are set up. A crate proved
// only as another's dependency is not counted, so the answer never says too much.
func askProofs(ctx context.Context, todo job, flags []string) proofSet {
	// Any option of Bazel's but a harmless one may leave a proof out, so none is chased singly.
	if todo.read.option != "" {
		return unsure("Passed on your own Bazel options ("+todo.read.option+
			"), so rtly does not say which proofs were checked.",
			"Run rtly check without "+todo.read.option+", or put it in .bazelrc")
	}

	run, faked := ctx.Value(builderKey{}).(builder)
	if !faked {
		run = ownBazel(nil)
	}

	ask := func(scope string) (proofSet, error) {
		args := slices.Concat(
			[]string{"query", keepGoing, noProgress, "--output=streamed_jsonproto"},
			flags,
			[]string{`kind("^(_library|_binary) rule$", ` + scope + ")"},
		)

		out, err := run.query(ctx, todo.root, args...)
		if err != nil {
			return proofSet{}, fmt.Errorf(
				"bazel query failed: %w",
				err,
			)
		}

		return readProofs(out)
	}

	scope, named := everything, "set("+strings.Join(todo.read.targets, " ")+")"
	if len(todo.read.targets) > 0 {
		scope = named
	}

	found, err := ask(todo.read.without(scope))
	if err != nil {
		return unsure(untold(err.Error()), "Fix that, then run rtly check again")
	}

	if scope == everything || len(found.checked)+len(found.left) > 0 {
		return found
	}

	next := "Run rtly check without a target to check every library"

	// An alias or a test names no library itself, but depends on it.
	behind, err := ask("deps(" + named + ", 1)")
	if err == nil && len(behind.checked) > 0 {
		next = "Check the library itself: rtly check -- " + strings.Join(behind.checked, " ")
	}

	return unsure(untold("only "+strings.Join(todo.read.targets, " ")+" was asked for"), next)
}

// without keeps the excluded targets out of a query.
func (r *readArgs) without(scope string) string {
	if len(r.excluded) == 0 {
		return scope
	}

	return scope + " except set(" + strings.Join(r.excluded, " ") + ")"
}

func readProofs(out []byte) (proofSet, error) {
	found := proofSet{
		why: map[string]string{}, files: map[string][]string{},
		unknown: nil, checked: nil, left: nil,
	}
	lines := json.NewDecoder(bytes.NewReader(out))

	for lines.More() {
		var next ruleQueried

		err := lines.Decode(&next)
		if err != nil {
			return found, fmt.Errorf("read what bazel query printed: %w", err)
		}

		found = found.with(next.Rule.Name, next.Rule.Attribute)
	}

	return found, nil
}

func (p proofSet) with(name string, attributes []ruleAttribute) proofSet {
	set := map[string]ruleAttribute{}
	for _, one := range attributes {
		set[one.Name] = one
	}

	_, rattle := set["proved"]
	// A crate's tests and a test's own harnesses are not the project's crates.
	if !rattle || strings.HasSuffix(name, testsSuffix) ||
		set["generator_function"].StringValue == "rattle_test" {
		return p
	}

	if why := switchedOff(set); why != "" {
		p.left = append(p.left, name+" ("+why+")")

		return p
	}

	p.checked = append(p.checked, name)
	p.files[name] = sourcesOf(set)

	if why := unbuiltWhy(set); why != "" {
		p.why[name] = why
	}

	return p
}

// switchedOff says why building a crate checks none of its proofs, or is empty.
func switchedOff(set map[string]ruleAttribute) string {
	onBuild, stated := set["proves_on_build"]

	switch {
	case !set["proved"].BooleanValue:
		return "proved = False"
	case stated && !onBuild.BooleanValue:
		return "proves_on_build = False"
	default:
		return ""
	}
}

const skippedHere = "may be skipped on this machine"

// unbuiltWhy says what may have kept Bazel from building a crate, or is empty.
func unbuiltWhy(set map[string]ruleAttribute) string {
	switch {
	case slices.Contains(set["tags"].StringListValue, "manual"):
		return "tagged manual"
	case len(set["target_compatible_with"].StringListValue) > 0:
		return skippedHere
	default:
		return ""
	}
}

func (p proofSet) lines() []string {
	total := len(p.checked) + len(p.left)

	switch {
	case p.unknown != nil:
		return []string{p.unknown.said}
	case total == 0:
		return []string{"No Rattle library or program here, so nothing was proved."}
	case len(p.left) == 0:
		return []string{fmt.Sprintf("Proofs hold for %s: %s", targetCount(total), some(p.checked))}
	}

	first := "No proofs were checked."
	if len(p.checked) > 0 {
		first = fmt.Sprintf("Proofs hold for %d of %d targets: %s",
			len(p.checked), total, some(p.checked))
	}

	return []string{first, "Not proved: " + some(p.left)}
}

func (p proofSet) none() bool {
	return p.unknown == nil && len(p.checked)+len(p.left) == 0
}

func unsure(unknown, next string) proofSet {
	return proofSet{
		why: nil, files: nil, unknown: &doubt{said: unknown, next: next}, checked: nil, left: nil,
	}
}

func untold(reason string) string {
	return "rtly cannot tell which proofs were checked: " + reason + "."
}

// step is the one thing to do about the targets that were left out.
func (p proofSet) step() string {
	var whys, byName []string

	off, where := map[string][]string{}, ""

	for _, one := range p.left {
		name, why, _ := strings.Cut(strings.TrimSuffix(one, ")"), " (")

		switch {
		case strings.HasSuffix(why, "= False"):
			if off[why] == nil {
				whys = append(whys, why)
			}

			off[why] = append(off[why], name)
		case why == skippedHere:
			byName, where = append(byName, name), ", on a machine they are made for"
		default:
			byName = append(byName, name)
		}
	}

	if len(whys) == 0 {
		return "Check them by name" + where + ": rtly check -- " + strings.Join(byName, " ")
	}

	for place, why := range whys {
		whys[place] = why + " from " + strings.Join(off[why], ", ")
	}

	next := "Remove " + strings.Join(whys, " and ")
	if others := slices.Concat(p.checked, byName); len(others) > 0 {
		next += ", or check the others by name: rtly check -- " + strings.Join(others, " ")
	}

	return next
}

func targetCount(count int) string {
	if count == 1 {
		return "1 target"
	}

	return fmt.Sprintf("%d targets", count)
}

func some(names []string) string {
	if len(names) <= namesShown {
		return strings.Join(names, ", ")
	}

	return fmt.Sprintf("%s and %d more",
		strings.Join(names[:namesShown], ", "), len(names)-namesShown)
}

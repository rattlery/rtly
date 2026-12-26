package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Flags after -- with which Bazel may leave a proof out.
var skipsProofs = regexp.MustCompile(`^--(?:norun_validations|run_validations=|nobuild$|build=|` +
	`output_groups|build_tag_filters|build_tests_only|config)`)

// proofs says which Rattle crates a finished build proved.
type proofSet struct {
	unknown       string
	checked, left []string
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
	none := proofSet{unknown: "", checked: nil, left: nil}

	if at := slices.IndexFunc(todo.extra, skipsProofs.MatchString); at >= 0 {
		none.unknown = "you passed " + todo.extra[at]

		return none
	}

	run, faked := ctx.Value(builderKey{}).(builder)
	if !faked {
		run = ownBazel(nil)
	}

	scope, named := everything, targets(todo.extra)
	if len(named) > 0 {
		scope = "set(" + strings.Join(named, " ") + ")"
	}

	args := slices.Concat(
		[]string{"query", "--keep_going", noProgress, "--output=streamed_jsonproto"},
		flags,
		[]string{`kind("^(_library|_binary) rule$", ` + scope + ")"},
	)

	out, err := run.query(ctx, todo.root, args...)
	if err != nil {
		none.unknown = "bazel query failed: " + err.Error()

		return none
	}

	found, err := readProofs(out)
	if err != nil {
		none.unknown = err.Error()

		return none
	}

	if len(named) > 0 && len(found.checked)+len(found.left) == 0 {
		found.unknown = "only " + strings.Join(named, " ") + " was asked for"
	}

	return found
}

func readProofs(out []byte) (proofSet, error) {
	found := proofSet{unknown: "", checked: nil, left: nil}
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
	if !rattle || strings.HasSuffix(name, ".tests") ||
		set["generator_function"].StringValue == "rattle_test" {
		return p
	}

	if why := leftOut(set); why != "" {
		p.left = append(p.left, name+" ("+why+")")
	} else {
		p.checked = append(p.checked, name)
	}

	return p
}

// leftOut says why building a crate need not check its proofs, or is empty.
func leftOut(set map[string]ruleAttribute) string {
	onBuild, stated := set["proves_on_build"]

	switch {
	case !set["proved"].BooleanValue:
		return "proved = False"
	case stated && !onBuild.BooleanValue:
		return "proves_on_build = False"
	case slices.Contains(set["tags"].StringListValue, "manual"):
		return "tagged manual"
	case len(set["target_compatible_with"].StringListValue) > 0:
		return "may be skipped on this machine"
	default:
		return ""
	}
}

func (p proofSet) lines() []string {
	total := len(p.checked) + len(p.left)

	switch {
	case p.unknown != "":
		return []string{"rtly cannot tell which proofs were checked: " + p.unknown + "."}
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
	return p.unknown == "" && len(p.checked)+len(p.left) == 0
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

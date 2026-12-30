package claims

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	rulePrefix  = "rattle_"
	depsAttr    = "deps"
	testAttr    = "test_deps"
	testRule    = "rattle_test"
	binaryRule  = "rattle_binary"
	indentStep  = "    "
	afterEquals = 2 // the name, "=" and then the value
	bothMarks   = 2 // "[" and "]"
	notInABuild = "is a link, so rtly leaves it alone"
)

var (
	// ErrNotLiteral says that rtly cannot edit the deps of a target.
	ErrNotLiteral = errors.New("its deps are not a plain list")
	errNoDeps     = errors.New("it has no deps list")
	errLinked     = errors.New(notInABuild)
	errTestDeps   = errors.New(
		"a rattle_test takes its dependencies from the " + testAttr + " of the target its crate names",
	)
)

// Target is a Rattle rule of a BUILD file.
type Target struct {
	File, Label string
	// crate is the label a rattle_test names, and runsCrate says that it is one.
	crate string
	// Line is where the rule starts in File.
	Line int
	// OfCrate marks a test that takes its dependencies from the library it tests.
	OfCrate   bool
	Test      bool
	Program   bool
	runsCrate bool
}

// Dep is one entry of a deps or test_deps list and the line it is on.
type Dep struct {
	File, Target, Label, Attr string
	Line                      int
}

// Targets lists the Rattle rules below dir.
func Targets(dir string) []Target {
	var out []Target

	for _, file := range bazel.BuildFiles(dir) {
		source, err := os.ReadFile(filepath.Join(dir, file)) //nolint:gosec // the project
		if err != nil {
			continue
		}

		for _, call := range rulesOf(string(source)) {
			if name := nameArgument(call); name != "" {
				rule := ruleOf(string(source), call)
				out = append(out, Target{
					File: file, Label: labelOf(file, name),
					Line: lineOf(string(source), call[0].at), Program: rule == binaryRule,
					OfCrate: valueAt(call, "crate") >= 0,
					Test:    strings.HasSuffix(rule, "_test"),
					crate:   crateOf(file, call), runsCrate: rule == testRule,
				})
			}
		}
	}

	return out
}

func crateOf(file string, call []token) string {
	start := valueAt(call, "crate")
	if start < 0 || at(call, start).kind != textToken {
		return ""
	}

	label := at(call, start).text
	if strings.HasPrefix(label, "//") || strings.HasPrefix(label, "@") {
		return TargetLabel(label)
	}

	return labelOf(file, strings.TrimPrefix(label, ":"))
}

// Plan is the new text of a BUILD file and the entries it gains.
type Plan struct {
	full, source string
	// Into is the target whose Attr list holds the entries, not the one asked for in a rattle_test.
	Into, Attr string
	Added      []Dep
}

// Write saves the file when it gains an entry.
func (p *Plan) Write() error {
	if len(p.Added) == 0 {
		return nil
	}

	return save(p.full, p.source)
}

// PlanDeps puts each label that is missing into the deps of target. A rattle_test can take none,
// so the labels go into the test_deps of the target its crate names.
func PlanDeps(dir string, target Target, labels []string) (Plan, error) {
	plan := Plan{full: "", source: "", Into: target.Label, Attr: depsAttr, Added: nil}

	if target.runsCrate {
		crate, found := crateTarget(dir, target.crate)
		if !found {
			return plan, errTestDeps
		}

		target, plan.Into, plan.Attr = crate, crate.Label, testAttr
	}

	plan.full = filepath.Join(dir, target.File)

	raw, err := os.ReadFile(plan.full)
	if err != nil {
		return plan, fmt.Errorf("read %s: %w", target.File, err)
	}

	plan.source = string(raw)

	for _, label := range labels {
		err = plan.put(target, label)
		if err != nil {
			return plan, err
		}
	}

	// Write would refuse, and a dry run has to say so too.
	if len(plan.Added) > 0 && pkgdir.Linked(plan.full) {
		return plan, fmt.Errorf("%s %w", target.File, errLinked)
	}

	return plan, nil
}

// crateTarget finds the library or binary with that label, which are what take test_deps.
func crateTarget(dir, label string) (Target, bool) {
	for _, one := range Targets(dir) {
		if one.Label == label && !one.Test && !one.OfCrate {
			return one, true
		}
	}

	return Target{
		File:      "",
		Label:     "",
		Line:      0,
		crate:     "",
		OfCrate:   false,
		Test:      false,
		runsCrate: false,
		Program:   false,
	}, false
}

// put adds label to the list of target, unless Bazel already gets it from there.
func (p *Plan) put(target Target, label string) error {
	same := func(one token) bool {
		return one.kind == textToken && fullLabel(one.text) == fullLabel(label)
	}

	// Bazel refuses a label that is in both lists.
	if p.Attr == testAttr {
		if deps, _ := depsOf(p.source, target, depsAttr); slices.ContainsFunc(deps, same) {
			p.Attr = depsAttr

			return nil
		}
	} else {
		p.source = drop(p.source, target, testAttr, same)
	}

	list, ok := depsOf(p.source, target, p.Attr)

	var done spliced

	switch {
	case !ok:
		var can bool

		done, can = newDeps(p.source, target, p.Attr, strconv.Quote(label))
		if !can {
			return unedited(p.source, target, p.Attr)
		}
	case slices.ContainsFunc(list, same):
		return nil
	default:
		done = insert(p.source, list, strconv.Quote(label))
	}

	p.source = done.source
	p.Added = append(p.Added, Dep{
		File: target.File, Target: target.Label, Label: label, Attr: p.Attr,
		Line: lineOf(done.source, done.at),
	})

	return nil
}

// DropDeps takes every label that points into module out of the plain deps lists below dir.
func DropDeps(dir, module string) ([]Dep, error) {
	var (
		out    []Dep
		failed []error
	)

	targets := Targets(dir)
	points := func(one token) bool {
		return one.kind == textToken && strings.HasPrefix(fullLabel(one.text), "@"+module+"//")
	}

	for _, file := range bazel.BuildFiles(dir) {
		full := filepath.Join(dir, file)

		raw, err := os.ReadFile(full) //nolint:gosec // the project
		if err != nil {
			continue
		}

		source, found := string(raw), []Dep{}

		for _, target := range targets {
			if target.File == file {
				for _, attr := range []string{depsAttr, testAttr} {
					found = append(found, entries(string(raw), target, attr, points)...)
					source = drop(source, target, attr, points)
				}
			}
		}

		if len(found) == 0 {
			continue
		}

		err = save(full, source)
		if err != nil {
			failed = append(failed, err)

			continue
		}

		out = append(out, found...)
	}

	return out, errors.Join(failed...)
}

func entries(source string, target Target, attr string, match func(token) bool) []Dep {
	list, _ := depsOf(source, target, attr)

	var out []Dep

	for _, one := range list {
		if match(one) {
			out = append(out, Dep{
				File: target.File, Target: target.Label, Label: one.text, Attr: attr,
				Line: lineOf(source, one.at),
			})
		}
	}

	return out
}

func drop(source string, target Target, attr string, match func(token) bool) string {
	for {
		list, ok := depsOf(source, target, attr)
		if !ok {
			return source
		}

		idx := slices.IndexFunc(list, match)
		if idx < 0 {
			return source
		}

		source = cut(source, list, idx)
	}
}

func labelOf(file, name string) string {
	call := &ruleCall{folder: path.Dir(file), name: name, crate: "", repos: nil, statesCrate: false}

	return call.label()
}

func save(full, source string) error {
	if pkgdir.Linked(full) {
		return fmt.Errorf("%s %w", filepath.Base(full), errLinked)
	}

	err := swap.File(full, []byte(source), swap.FilePerm)
	if err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(full), err)
	}

	return nil
}

// rulesOf gives the tokens of each Rattle rule call, from its opening to its closing mark.
func rulesOf(source string) [][]token {
	tokens := tokensOf(source)

	var out [][]token

	for idx, one := range tokens {
		if one.kind != wordToken || !strings.HasPrefix(one.text, rulePrefix) ||
			!at(tokens, idx+1).is(markToken, "(") || at(tokens, idx-1).is(markToken, ".") {
			continue
		}

		if size := span(tokens[idx+1:]); size > 0 {
			out = append(out, tokens[idx+1:idx+1+size])
		}
	}

	return out
}

// span counts the tokens up to the mark that closes the first one.
func span(tokens []token) int {
	depth := 0

	for idx, one := range tokens {
		depth += one.nesting()
		if depth == 0 {
			return idx + 1
		}
	}

	return 0
}

// valueAt says where the value of an argument of the call starts, or -1.
func valueAt(call []token, name string) int {
	depth := 0

	for idx, one := range call {
		depth += one.nesting()
		if depth == 1 && one.is(wordToken, name) && at(call, idx+1).is(markToken, "=") {
			return idx + afterEquals
		}
	}

	return -1
}

func unedited(source string, target Target, attr string) error {
	if attr == testAttr {
		return fmt.Errorf("%w, and rtly cannot edit that list of %s", errTestDeps, target.Label)
	}

	for _, call := range rulesOf(source) {
		if labelOf(target.File, nameArgument(call)) == target.Label && valueAt(call, attr) < 0 {
			return errNoDeps
		}
	}

	return ErrNotLiteral
}

// newDeps writes a list into a target that has none and can take one.
func newDeps(source string, target Target, attr, quoted string) (spliced, bool) {
	for _, call := range rulesOf(source) {
		if labelOf(target.File, nameArgument(call)) != target.Label {
			continue
		}

		rule := ruleOf(source, call)
		takesDeps := slices.ContainsFunc([]string{"_library", "_binary", "_test", "_macro"},
			func(end string) bool { return strings.HasSuffix(rule, end) })
		// "**" may already pass deps.
		starred := slices.ContainsFunc(call, func(one token) bool { return one.is(markToken, "*") })

		if !takesDeps || starred || valueAt(call, attr) >= 0 {
			break
		}

		done := insert(source, call, attr+" = ["+quoted+"]")
		done.at += len(attr + " = [")

		return done, true
	}

	return spliced{source: "", at: 0}, false
}

// ruleOf is the name of the rule that the call, from its opening mark, is made with.
func ruleOf(source string, call []token) string {
	head := strings.TrimRight(source[:call[0].at], " \t\r\n")

	return head[strings.LastIndex(head, rulePrefix):]
}

// depsOf gives the attr list of the target from "[" to "]", when it holds only strings.
func depsOf(source string, target Target, attr string) ([]token, bool) {
	for _, call := range rulesOf(source) {
		if labelOf(target.File, nameArgument(call)) != target.Label {
			continue
		}

		start := valueAt(call, attr)
		if start < 0 || !at(call, start).is(markToken, "[") {
			return nil, false
		}

		size := span(call[start:])
		after := at(call, start+size)

		if size == 0 || !after.is(markToken, ",") && !after.is(markToken, ")") {
			return nil, false
		}

		list := call[start : start+size]

		return list, onlyStrings(list[1 : size-1])
	}

	return nil, false
}

func onlyStrings(entries []token) bool {
	for idx, one := range entries {
		if idx%2 == 0 && one.kind != textToken || idx%2 == 1 && !one.is(markToken, ",") {
			return false
		}
	}

	return true
}

// spliced is a text with a new entry and where that entry starts.
type spliced struct {
	source string
	at     int
}

// insert adds quoted as the last entry of the list.
func insert(source string, list []token, quoted string) spliced {
	open, end := list[0], list[len(list)-1]
	lineStart := strings.LastIndexByte(source[:end.at], '\n') + 1

	if lineStart > open.at && strings.TrimSpace(source[lineStart:end.at]) == "" {
		return insertLine(source, list, quoted, lineStart)
	}

	last := list[len(list)-2]
	spot, text := last.end, ", "+quoted

	switch {
	case len(list) == bothMarks:
		spot, text = open.end, quoted
	case last.is(markToken, ","):
		text = " " + quoted
	default:
	}

	return spliced{source: source[:spot] + text + source[spot:], at: spot + len(text) - len(quoted)}
}

// insertLine gives the entry a line of its own, before the line of the closing mark.
func insertLine(source string, list []token, quoted string, lineStart int) spliced {
	open, end := list[0], list[len(list)-1]
	indent := source[lineStart:end.at] + indentStep
	head := source[:lineStart]

	if len(list) > bothMarks {
		last := list[len(list)-2]
		item := last

		if last.is(markToken, ",") {
			item = list[len(list)-3]
		} else {
			head = source[:last.end] + "," + source[last.end:lineStart]
		}

		if from := strings.LastIndexByte(source[:item.at], '\n') + 1; from > open.at {
			line := source[from:item.at]
			indent = line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		}
	}

	newline := "\n"
	if strings.Contains(source, "\r\n") {
		newline = "\r\n"
	}

	return spliced{
		source: head + indent + quoted + "," + newline + source[lineStart:],
		at:     len(head) + len(indent),
	}
}

// cut takes the entry at idx out of the list, with its line when nothing else is on it.
func cut(source string, list []token, idx int) string {
	one, next, prev := list[idx], list[idx+1], list[idx-1]

	end := one.end
	if next.is(markToken, ",") {
		end = next.end
	}

	lineStart := strings.LastIndexByte(source[:one.at], '\n') + 1
	rest, _, _ := strings.Cut(source[end:], "\n")
	alone := strings.TrimSpace(source[lineStart:one.at]) == ""
	start := one.at

	switch {
	case alone && strings.TrimSpace(rest) == "":
		start, end = lineStart, min(len(source), end+len(rest)+1)
	case next.is(markToken, ",") || alone && strings.HasPrefix(strings.TrimSpace(rest), "#"):
		end = len(source) - len(strings.TrimLeft(source[end:], " \t"))
	case prev.is(markToken, ",") && !strings.Contains(source[prev.end:one.at], "#"):
		start = prev.at
	default:
	}

	return source[:start] + source[end:]
}

func fullLabel(label string) string {
	if !strings.HasPrefix(label, "@") && !strings.HasPrefix(label, "//") {
		return label
	}

	repo, target, found := strings.Cut(label, "//")
	if !found {
		return label + "//:" + strings.TrimLeft(label, "@")
	}

	if !strings.Contains(target, ":") {
		target += ":" + path.Base(target)
	}

	return repo + "//" + target
}

// TargetLabel reads a target as a user types it, such as :app, app or //tools.
func TargetLabel(typed string) string {
	// "@//" and "@@//" also name this project.
	if rest := strings.TrimLeft(typed, "@"); strings.HasPrefix(rest, "//") {
		return fullLabel(rest)
	}

	switch {
	// Git Bash hands //folder:target over as /folder:target.
	case strings.HasPrefix(typed, "/"):
		return fullLabel("/" + typed)
	case strings.HasPrefix(typed, ":"):
		return "//" + typed
	case strings.Contains(typed, ":"):
		return fullLabel("//" + typed)
	default:
		return "//:" + typed
	}
}

func lineOf(source string, at int) int { return strings.Count(source[:at], "\n") + 1 }

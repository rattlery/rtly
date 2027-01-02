package goals

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	errorTitle = regexp.MustCompile(`^error(?:\[[^\]]*\])?: (.*)$`)
	errorPlace = regexp.MustCompile(`^\s*--> (.+):(\d+):(\d+)$`)
	excerpt    = regexp.MustCompile(`^\s*\d*\s*\|( |$)`)
	anttError  = regexp.MustCompile(`^(\S.*?\.antt):(\d+):(\d+): (.*)$`)
	anttKind   = regexp.MustCompile(`^(\w+): (.*)$`)
	anttHole   = regexp.MustCompile("^goal (\\S+) in `([^`]+)`$")
	openTitle  = regexp.MustCompile(
		"^`([^`]+)` has goals that (?:proofs/ doesn't answer|its tactic doesn't prove)$")
	goalLine = regexp.MustCompile(`^goal (.+?)(?:, line (\d+))? : (.*)$`)
	quoted   = regexp.MustCompile("`([^`\\s]+)` = `([^`]*)`")
	plain    = regexp.MustCompile(`([\w.'-]+)\s*=\s*([^,;]+)`)
)

const (
	bodyIndent = 4
	deepIndent = 6
	answerHead = "answer each goal in proofs/"
	example    = "possible counterexample:"
	fails      = "the goal fails"
	turnstile  = "⊢ "
)

// Read takes the open goals and the other errors out of what the compiler or Bazel printed.
// A line of an error that it does not know stays with its goal or its error.
func Read(out string) ([]Goal, []Problem) {
	lines := strings.Split(strings.ReplaceAll(out, "\r", ""), "\n")

	var (
		goals    []Goal
		problems []Problem
	)

	for next := 0; next < len(lines); {
		if found := anttError.FindStringSubmatch(lines[next]); found != nil {
			body := indented(lines[next+1:])
			next += 1 + len(body)

			if hole, open := anttGoal(found, body); open {
				goals = keepGoal(goals, &hole)
			} else {
				problems = keepProblem(problems, anttProblem(found, body))
			}

			continue
		}

		found := errorTitle.FindStringSubmatch(lines[next])
		if found == nil {
			next++

			continue
		}

		block := readBlock(lines[next+1:])
		next += 1 + block.size
		block.title = found[1]

		if open := openTitle.FindStringSubmatch(block.title); open != nil {
			found := block.goals(open[1])
			for place := range found {
				goals = keepGoal(goals, &found[place])
			}

			continue
		}

		problems = keepProblem(problems, block.problem())
	}

	return goals, problems
}

// block is one error of rattle.
type block struct {
	title, file  string
	body         []string
	line, column int
	// size is the number of lines after the title.
	size int
}

func readBlock(lines []string) block {
	got := block{title: "", file: "", body: nil, line: 0, column: 0, size: 0}
	used := 0

	if len(lines) > 0 {
		if place := errorPlace.FindStringSubmatch(lines[0]); place != nil {
			got.file, got.line, got.column = place[1], number(place[2]), number(place[3])
			used = 1

			for used < len(lines) && excerpt.MatchString(lines[used]) {
				used++
			}
		}
	}

	got.body = indented(lines[used:])

	got.size = used + len(got.body)

	return got
}

func indented(lines []string) []string {
	end := 0
	for end < len(lines) && strings.HasPrefix(lines[end], "  ") {
		end++
	}

	return lines[:end]
}

func number(text string) int {
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0
	}

	return value
}

func (b *block) problem() Problem {
	text := make([]string, 1, 1+len(b.body))
	text[0] = b.title

	for _, line := range b.body {
		text = append(text, strings.TrimSpace(line))
	}

	return Problem{
		File:   b.file,
		Code:   "",
		Text:   strings.Join(text, "\n"),
		Line:   b.line,
		Column: b.column,
	}
}

// anttGoal reads a hole of AnTT, which is an open goal and no error.
func anttGoal(found, body []string) (Goal, bool) {
	hole := anttHole.FindStringSubmatch(found[4])
	if hole == nil {
		return Goal{}, false //nolint:exhaustruct_v5 // no goal
	}

	var facts, statement []string

	for _, line := range body {
		line = strings.TrimSpace(line)
		after, turned := strings.CutPrefix(line, turnstile)

		switch {
		case turned:
			statement = append(statement, after)
		case statement != nil:
			statement = append(statement, line)
		default:
			facts = append(facts, line)
		}
	}

	return Goal{
		File: found[1], Function: hole[2], Name: hole[1], Statement: strings.Join(statement, "\n"),
		Answer: "", Facts: facts, Example: nil,
		Mark: Mark{Path: "", Hash: [32]byte{}, Offset: 0},
		Line: number(found[2]), Column: number(found[3]),
	}, statement != nil
}

func anttProblem(found, body []string) Problem {
	code, text := "", found[4]
	if kind := anttKind.FindStringSubmatch(text); kind != nil {
		code, text = kind[1], kind[2]
	}

	text = strings.Join(append([]string{text}, body...), "\n")

	return Problem{
		File: found[1], Code: code, Text: text, Line: number(found[2]), Column: number(found[3]),
	}
}

// openBlock collects the parts of a block of goals as its lines come.
type openBlock struct {
	facts, stub []string
	goals       []Goal
	notes       [][]string
	// trailer is set once the advice below the goals began, answering inside the stub to paste.
	trailer, answering, counter, failing bool
}

func (b *block) goals(function string) []Goal {
	got := openBlock{
		facts: nil, stub: nil, goals: nil, notes: nil,
		trailer: false, answering: false, counter: false, failing: false,
	}

	for _, line := range b.body {
		if len(line)-len(strings.TrimLeft(line, " ")) <= bodyIndent {
			got.head(strings.TrimSpace(line))
		} else {
			got.deeper(line[min(len(line), deepIndent):])
		}
	}

	if len(got.goals) == 0 {
		got.add("", "", 0)
	}

	for place := range got.goals {
		goal := &got.goals[place]
		goal.File, goal.Function = b.file, function
		goal.Facts = slices.Concat(got.facts, got.notes[place])
		goal.Answer = strings.Join(got.stub, "\n")

		if goal.Line == 0 || goal.Line == b.line {
			goal.Line, goal.Column = b.line, b.column
		}
	}

	return got.goals
}

func (o *openBlock) add(name, statement string, line int) {
	o.goals = append(o.goals, Goal{
		File: "", Function: "", Name: name, Statement: statement, Answer: "",
		Facts: nil, Example: nil, Mark: Mark{Path: "", Hash: [32]byte{}, Offset: 0},
		Line: line, Column: 1,
	})
	o.notes = append(o.notes, nil)
}

// head takes a line at the depth of the goals.
func (o *openBlock) head(line string) {
	o.answering, o.counter, o.failing = false, false, false

	if found := goalLine.FindStringSubmatch(line); found != nil {
		o.trailer = false
		o.add(found[1], found[3], number(found[2]))

		return
	}

	o.trailer = o.trailer || len(o.goals) > 0

	if strings.Contains(line, answerHead) {
		o.trailer, o.answering = true, true

		return
	}

	o.facts = append(o.facts, line)
}

// deeper takes a line below a goal, a heading or the facts.
func (o *openBlock) deeper(line string) {
	switch {
	case o.answering:
		o.stub = append(o.stub, line)
	case o.trailer:
		o.facts = append(o.facts, line)
	case len(o.goals) > 0:
		o.note(line)
	default:
		o.facts = joined(o.facts, line)
	}
}

func (o *openBlock) note(line string) {
	last := len(o.goals) - 1
	o.notes[last] = joined(o.notes[last], line)
	goal := &o.goals[last]

	if _, after, found := strings.Cut(line, example); found {
		o.counter = true
		line = after
	}

	o.failing = o.failing || strings.Contains(line, fails)
	found := quoted.FindAllStringSubmatch(line, -1)

	switch {
	case len(found) > 0 && (o.counter || o.failing):
	case o.counter:
		found = plain.FindAllStringSubmatch(line, -1)
	default:
		return
	}

	for _, one := range found {
		name := strings.TrimPrefix(strings.TrimPrefix(one[1], "known."), "args.")
		goal.Example = append(goal.Example, Value{Name: name, Text: strings.TrimSpace(one[2])})
	}
}

// joined keeps a fact that runs over several lines as one.
func joined(facts []string, line string) []string {
	more := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "|") ||
		strings.HasPrefix(line, "}")
	if more && len(facts) > 0 {
		facts[len(facts)-1] += "\n" + line

		return facts
	}

	return append(facts, line)
}

// keepGoal leaves out what a second target of the same crate said again.
func keepGoal(goals []Goal, next *Goal) []Goal {
	if slices.ContainsFunc(goals, func(old Goal) bool {
		return old.File == next.File && old.Function == next.Function && old.Name == next.Name &&
			old.Line == next.Line && old.Statement == next.Statement
	}) {
		return goals
	}

	return append(goals, *next)
}

func keepProblem(problems []Problem, next Problem) []Problem {
	if slices.Contains(problems, next) {
		return problems
	}

	return append(problems, next)
}

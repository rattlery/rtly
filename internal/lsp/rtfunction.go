package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/ide"
)

const (
	commandCheckFunction = "rattlery.server.checkFunction"
	titleCheckFunction   = "Check this function"
	trialCancelled       = "Cancelled. Nothing was checked."
	trialReplaced        = "Stopped by a newer run or an edit. Nothing was checked."
	noFunction           = "nothing was run: there is no function there"
	noFunctionCargo      = "Checking one function works in Bazel projects, not in cargo rattle ones."
	theoremStep          = "theorem"
	theoremActions       = `mnemonic("RattleTheorem", %s)`
	aspectPrefix         = "rtly_aspect_"
	// A trial reads what the contracts steps of the crate and those below it wrote. This builds
	// them, and no theorem.
	aspectRule = `load("@rattle//bazel:logic.bzl", "LogicInfo")
load("@rattle//bazel:proofs.bzl", "ProofInfo")

def _impl(target, ctx):
    deps = getattr(ctx.rule.attr, "deps", [])
    crates = [target] if ProofInfo in target else deps
    sets = []
    for crate in crates + deps:
        if ProofInfo in crate:
            sets += [crate[ProofInfo].all_contracts, crate[ProofInfo].all_records]
        if OutputGroupInfo in crate and hasattr(crate[OutputGroupInfo], "code"):
            sets.append(crate[OutputGroupInfo].code)
    logic = getattr(ctx.rule.attr, "logic", None)
    if logic and LogicInfo in logic:
        info = logic[LogicInfo]
        sets.append(depset([info.checked, info.hashes], transitive = [info.sources]))
    sets.append(depset(getattr(ctx.rule.files, "_rattle", [])))
    return [OutputGroupInfo(rtly_inputs = depset(transitive = sets))]

inputs = aspect(implementation = _impl)
`
)

var (
	errNoTheorem = errors.New("this file is in no Rattle library or binary that Bazel proves")
	errTrial     = errors.New("the function could not be tried, and the rtly log says why")
)

// picked is one function of an open file.
type picked struct {
	item      *ide.Item
	root, uri string
	name      string
	// compiled is the function as the compiler names it within the module of its file.
	compiled string
	siblings []string
}

// functionSaid answers the command. Open counts the goals a trial left, which is no proof.
type functionSaid struct {
	Function string   `json:"function"`
	Message  string   `json:"message"`
	Also     []string `json:"also,omitempty"`
	Open     int      `json:"open"`
	Errors   int      `json:"errors"`
}

//nolint:gocritic // the signature is Feature's
func (l *live) lenses(_ context.Context, place Place) []Lens {
	if place.File == nil || place.File.Lang != ide.Rattle || !l.runs(place.Doc.Path) {
		return nil
	}

	var out []Lens

	for index := range place.File.Items {
		item := &place.File.Items[index]
		if item.Kind != ide.Func || item.Test {
			continue
		}

		at := place.Doc.Position(item.At.Start, l.server.Encoding())
		args := fileArgs(place.Doc.URI)
		args.Query, args.Limit = item.Path, at.Line+1
		out = append(out, Lens{
			Range: Range{Start: at, End: at},
			Command: &Command{
				Title: titleCheckFunction, Command: commandCheckFunction, Arguments: []any{args},
			},
		})
	}

	return out
}

// lineOf is the 1-based line of a place in a text.
func lineOf(text string, at int) int {
	return 1 + strings.Count(text[:at], "\n")
}

// chosen is the function the command names: by Query, its path, and Limit, its line, or else the
// function around that line.
func chosen(file *ide.File, query string, line int) *ide.Item {
	var around *ide.Item

	for index := range file.Items {
		item := &file.Items[index]
		if item.Kind != ide.Func {
			continue
		}

		if query != "" {
			if item.Path == query && (line == 0 || line == lineOf(file.Text, item.At.Start)) {
				return item
			}
		} else if lineOf(file.Text, item.Whole.Start) <= line &&
			line <= lineOf(file.Text, max(item.Whole.End, item.At.End)) {
			around = item
		}
	}

	return around
}

// functionAsk is what the command names, once something may run for it.
type functionAsk struct {
	root, file string
	args       CommandArgs
}

// asked reads the command and says why nothing may run for its file.
func (l *live) asked(raw json.RawMessage) (functionAsk, error) {
	var (
		params commandParams
		none   functionAsk
	)

	err := json.Unmarshal(raw, &params)
	if err != nil || len(params.Arguments) != 1 {
		return none, &Error{Code: codeInvalidParams, Message: oneArgument}
	}

	args := params.Arguments[0]
	root, known := l.checker.dir(args.Folder)
	file, isFile := PathOf(args.Folder)

	switch {
	case !known || !isFile || !l.server.inWorkspace(args.Folder):
		return none, &Error{
			Code:    codeInvalidParams,
			Message: "nothing was run: the file is not in a folder open in the editor",
		}
	case !l.checker.can(args.Folder).Trusted:
		return none, &Error{
			Code: codeInvalidParams, Message: noCheckTrust + l.server.howToTrust(),
		}
	case l.checker.inCargo(file):
		return none, &Error{Code: codeRequestFailed, Message: noFunctionCargo}
	}

	if why := l.checker.blocked(file); why != "" {
		return none, &Error{Code: codeRequestFailed, Message: why}
	}

	return functionAsk{root: root, file: file, args: args}, nil
}

func (l *live) ask(ctx context.Context, raw json.RawMessage) (picked, error) {
	var none picked

	want, err := l.asked(raw)
	if err != nil {
		return none, err
	}

	root, args := want.root, want.args
	name := below(root, filepath.Clean(want.file))

	text, found := l.checker.sources(ctx, root)[name]
	if !found || langOf(name) != LanguageRattle {
		return none, &Error{Code: codeInvalidParams, Message: noFunction}
	}

	read := ide.Read(name, text)

	item := chosen(read, args.Query, args.Limit)
	if item == nil {
		return none, &Error{Code: codeInvalidParams, Message: noFunction}
	}

	out := picked{
		item: item, root: root, uri: args.Folder, name: name,
		compiled: read.CompilerName(item), siblings: nil,
	}

	// The compiler takes --only as the start of a name.
	for index := range read.Items {
		other := &read.Items[index]
		if other.Kind == ide.Func && other.Path != item.Path &&
			strings.HasPrefix(read.CompilerName(other), out.compiled) {
			out.siblings = append(out.siblings, other.Path)
		}
	}

	return out, nil
}

func (l *live) function(ctx context.Context, raw json.RawMessage) (any, error) {
	one, err := l.ask(ctx, raw)
	if err != nil {
		return nil, err
	}

	ctx, shown := l.progress(ctx, raw, titleCheckFunction+": "+one.item.Path)

	got, err := l.alone(ctx, &one, shown)

	switch _, stopped := got.(map[string]bool); {
	case ctx.Err() != nil:
		shown.ended(trialCancelled)

		return nil, &Error{Code: codeCancelled, Message: cancelledWords}
	case stopped:
		shown.ended(trialReplaced)
	default:
		shown.done()
	}

	return got, err
}

func (l *live) progress(
	ctx context.Context, raw json.RawMessage, title string,
) (context.Context, *progressing) {
	var client struct {
		WorkDoneToken json.RawMessage `json:"workDoneToken"`
	}

	none := &progressing{server: l.server, cancel: func() {}, token: "", wire: nil}

	if json.Unmarshal(raw, &client) == nil && len(client.WorkDoneToken) > 0 &&
		string(client.WorkDoneToken) != "null" {
		ctx, none.cancel = context.WithCancel(ctx)
		none.token, none.wire = tokenKey(client.WorkDoneToken), client.WorkDoneToken
		l.server.stops.Store(none.token, none.cancel)
		none.begin(title)

		return ctx, none
	}

	if !l.server.progresses {
		return ctx, none
	}

	return l.server.ownProgress(ctx,
		"rtly-function-progress-"+strconv.FormatInt(l.trials.Add(1), 10), title)
}

func (l *live) alone(ctx context.Context, one *picked, shown *progressing) (any, error) {
	stopped := map[string]bool{checkStopped: true}

	ctx, left, entered := l.enter(ctx, sourceFunction+" "+one.root)
	if !entered {
		return stopped, nil
	}

	defer left()

	set := l.checker.settings()

	limit, done := bounded(ctx, set)
	defer done()

	shown.report("Building what the trial needs")

	made, drop, err := l.private(limit, one.root)
	if err != nil {
		return nil, l.plain(err, errTooBig)
	}

	defer drop()

	said, found, err := l.trial(limit, one, &made, set, shown.report)

	switch {
	case ctx.Err() != nil || l.stale(ctx, one.root, &made):
		return stopped, nil
	case limit.Err() != nil:
		return nil, &Error{
			Code:    codeRequestFailed,
			Message: fmt.Sprintf("The trial was stopped after %d seconds.", set.Timeout),
		}
	case err != nil:
		return nil, l.plain(err, errNoTheorem)
	}

	l.publishFunction(one.root, found)
	l.server.Notify(methodShowMessage,
		shownMessage{Type: logInfo, Message: "rtly: " + said.Message})

	return said, nil
}

// plain answers with a sentence of our own. Compiler and system text can quote a package, and an
// editor draws a link in it, so it goes to the log.
func (l *live) plain(err, ours error) *Error {
	if !errors.Is(err, ours) {
		l.server.log(logWarning, "rtly: the trial: "+err.Error())
		err = errTrial
	}

	return &Error{Code: codeRequestFailed, Message: err.Error()}
}

// theoremOf is the theorem of the crate that holds a file, not that of its tests.
func theoremOf(raw []byte, file string) (crate, error) {
	var graph actionGraph

	err := json.Unmarshal(raw, &graph)
	if err != nil {
		return crate{}, fmt.Errorf("read what Bazel builds: %w", err)
	}

	graph.Actions = slices.DeleteFunc(graph.Actions, func(one graphAction) bool {
		at := slices.Index(one.Arguments, "--output")

		return at < 0 || at+1 == len(one.Arguments) ||
			!strings.HasSuffix(one.Arguments[at+1], "."+theoremStep)
	})
	// A crate and its tests share a root, and the crate's own line has no --tests.
	slices.SortStableFunc(graph.Actions, func(a, b graphAction) int {
		return strings.Count(strings.Join(a.Arguments, " "), " --tests ") -
			strings.Count(strings.Join(b.Arguments, " "), " --tests ")
	})

	kept, err := json.Marshal(graph)
	if err != nil {
		return crate{}, fmt.Errorf("read what Bazel builds: %w", err)
	}

	found, err := crateOf(kept, file)
	if errors.Is(err, errNoCrate) {
		return found, errNoTheorem
	}

	return found, err
}

// trialLine turns the line that writes a theorem into a trial of one function alone.
func trialLine(line []string, output, only string) []string {
	var out []string

	for index := 0; index < len(line); index++ {
		switch {
		case index == 1 && line[index] == theoremStep:
			out = append(out, theoremStep, "--only", only, "--trial", "--no-callees")
		case line[index] == "--output" && index+1 < len(line):
			out = append(out, line[index], output)
			index++
		default:
			out = append(out, line[index])
		}
	}

	return out
}

// onlyName is the function as --only takes it and its errors print it: the parts joined by "-",
// with no crate name in front.
func onlyName(line []string, file, compiled string) string {
	root := line[len(line)-1]
	if file == root {
		return compiled
	}

	dir := strings.TrimPrefix(path.Dir(root)+"/", "./")
	if module := ide.ModuleOf(strings.TrimPrefix(file, dir)); module != "" {
		return strings.ReplaceAll(module, "::", "-") + "-" + compiled
	}

	return compiled
}

// trial tries one function of the copy.
func (l *live) trial(
	ctx context.Context, one *picked, made *copied, set CheckSettings, report func(string),
) (functionSaid, map[string][]Diagnostic, error) {
	var none functionSaid

	target, err := packageOf(one.root, filepath.Join(one.root, filepath.FromSlash(one.name)))
	if err != nil {
		return none, nil, err
	}

	drop, err := l.plantAspect(made.dir)
	if err != nil {
		return none, nil, err
	}

	defer drop()

	asked, err := l.bazel(ctx, made.dir, "aquery",
		fmt.Sprintf(theoremActions, target), "--output=jsonproto")
	if err != nil {
		return l.failed(ctx, one, made, asked.said, err)
	}

	found, err := theoremOf(asked.out, one.name)
	if err != nil {
		return none, nil, err
	}

	args := buildArgs(set, "rtly_inputs", found.label)
	args = slices.Insert(args, len(args)-1, "--aspects=//"+l.aspect+":inputs.bzl%inputs")

	built, err := l.bazel(ctx, made.dir, args...)
	if err != nil {
		return l.failed(ctx, one, made, built.said, err)
	}

	where, err := l.bazel(ctx, made.dir, infoVerb, "execution_root")
	if err != nil {
		return l.failed(ctx, one, made, where.said, err)
	}

	report("Trying the function")

	name := onlyName(found.line, one.name, one.compiled)
	output := filepath.Join(made.dir, l.aspect, "trial."+theoremStep)
	tried, err := l.prove(ctx, strings.TrimSpace(string(where.out)), found.env,
		trialLine(found.line, output, name))

	return l.answer(ctx, one, made, name, tried, err)
}

// plantAspect writes the aspect into a folder of the copy that is new, so that the trial and its
// output go through no link of the project.
func (l *live) plantAspect(dir string) (func(), error) {
	into, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("write into the copy: %w", err)
	}

	drop := func() {
		_ = into.RemoveAll(l.aspect) //nolint:errcheck // the copy is removed at the end
		_ = into.Close()             //nolint:errcheck // nothing is left to write
	}

	_ = into.RemoveAll(l.aspect) //nolint:errcheck // making tells

	err = into.Mkdir(l.aspect, ownFolder)
	if err == nil {
		err = errors.Join(
			into.WriteFile(path.Join(l.aspect, buildName), nil, ownFile),
			into.WriteFile(path.Join(l.aspect, "inputs.bzl"), []byte(aspectRule), ownFile),
		)
	}

	if err != nil {
		drop()

		return nil, fmt.Errorf("write into the copy: %w", err)
	}

	return drop, nil
}

// failed answers where the crate did not build as far as a trial needs.
func (l *live) failed(
	ctx context.Context, one *picked, made *copied, wrote []byte, ran error,
) (functionSaid, map[string][]Diagnostic, error) {
	_, problems := goals.Read(string(wrote))
	if len(problems) == 0 {
		return functionSaid{}, nil, fmt.Errorf("%w: %s", ran, lastLines(wrote))
	}

	found := map[string][]Diagnostic{}

	for index := range problems {
		problem := &problems[index]
		l.diagnose(ctx, found, one.root, made,
			problem.File, problem.Line, severityError, problem.Text)
	}

	name := one.item.Path

	l.server.log(logWarning, "rtly: the compiler said: "+lastLines(wrote))

	return functionSaid{
		Function: name, Also: nil, Open: 0, Errors: len(problems),
		Message: fmt.Sprintf("%#q was not tried: the compiler reports %s.",
			name, plural(len(problems), "error")),
	}, found, nil
}

func (l *live) answer(
	ctx context.Context, one *picked, made *copied, name string, wrote []byte, ran error,
) (functionSaid, map[string][]Diagnostic, error) {
	open, problems := goals.Read(string(wrote))
	if ran != nil && len(open) == 0 && len(problems) == 0 {
		return functionSaid{}, nil, fmt.Errorf("%w: %s", ran, lastLines(wrote))
	}

	if len(problems) > 0 {
		return l.failed(ctx, one, made, wrote, ran)
	}

	out := functionSaid{
		Function: one.item.Path, Message: "", Also: one.siblings, Open: 0, Errors: 0,
	}
	found := map[string][]Diagnostic{}

	for index := range open {
		goal := &open[index]
		if goal.Function != name {
			continue
		}

		out.Open++

		l.diagnose(ctx, found, one.root, made, goal.File, goal.Line, severityOpen, said(goal))
	}

	if ran != nil && out.Open == 0 {
		l.server.log(logWarning, "rtly: the compiler said: "+lastLines(wrote))
	}

	out.Message = trialMessage(&out, ran != nil)

	return out, found, nil
}

// trialMessage says what a trial found, and that it is no proof.
func trialMessage(out *functionSaid, failed bool) string {
	text := fmt.Sprintf("A trial of %#q alone found no open goal.", out.Function)

	switch {
	case out.Open > 0:
		text = fmt.Sprintf("A trial of %#q alone left %s open.", out.Function,
			plural(out.Open, "goal"))
	case failed:
		text = fmt.Sprintf("A trial of %#q alone failed in what it names. The rtly log says why.",
			out.Function)
	default:
	}

	text += " Nothing is marked as checked, and a full check can still fail."
	if len(out.Also) > 0 {
		text += " The compiler takes names by their start, so it also tried " +
			strings.Join(out.Also, ", ") + "."
	}

	return text
}

func plural(count int, what string) string {
	if count == 1 {
		return "1 " + what
	}

	return fmt.Sprintf("%d %ss", count, what)
}

func lastLines(said []byte) string {
	const kept = 8

	lines := strings.Split(strings.TrimSpace(string(said)), "\n")

	return clipped(strings.Join(lines[max(0, len(lines)-kept):], "\n"))
}

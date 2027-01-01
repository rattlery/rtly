package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/say"
)

// Exit codes of bazel and antt.
const (
	bazelBuildFailed = 1
	bazelBadCommand  = 2
	bazelTestsFailed = 3
	bazelNoTests     = 4
	bazelStopped     = 8

	anttRefused   = 1
	anttBadCall   = 2
	anttCannotSay = 3
)

const (
	logLines    = 20
	errorLines  = 10
	namesShown  = 5
	resultState = 2
)

var (
	errProof       = errors.New("a proof failed")
	errBuild       = errors.New("the build failed")
	errTests       = errors.New("tests failed")
	errNothing     = errors.New("nothing was proved")
	errUnproved    = errors.New("not every proof was checked")
	errUnread      = errors.New("a folder could not be read")
	errAnttRefused = errors.New("antt refused the project")
	errAnttProject = errors.New("antt could not check the project")
	errAnttUnsure  = errors.New("antt could not tell")
)

var (
	testResult = regexp.MustCompile(
		`(?m)^(//\S+)\s+(?:\(cached\) )?(PASSED|FLAKY|FAILED|TIMEOUT|SKIPPED|NO STATUS)\b`)
	// Rattle's checking steps that are proofs, as its Bazel rules name them.
	proofStep = regexp.MustCompile(
		`Checking the (?:contracts|theorem|typing|verdict) of (\S+) failed`,
	)
	failedStep = regexp.MustCompile(`(?m)^ERROR: .*? of (//\S+|@\S+) failed`)
	// antt counts what it accepted, and exits 0 also when that is nothing.
	someAdmitted = regexp.MustCompile(`\b[1-9]\d* declaration\(s\) admitted`)
	testLog      = regexp.MustCompile(`(?s)=+ Test output for [^\n]*\n(.*?)\n=+(?:\n|$)`)
	bazelError   = regexp.MustCompile(`(?m)^ERROR: .*$`)
)

// results are the test targets by how Bazel's summary says each ended.
func results(out string) map[string][]string {
	found := map[string][]string{}

	for _, line := range testResult.FindAllStringSubmatch(out, -1) {
		found[line[resultState]] = append(found[line[resultState]], line[1])
	}

	return found
}

func sayPassed(deps env, todo job, got ran, built *buildRecord, proved proofSet) error {
	if todo.command == cmdTest && todo.env == nil {
		sayTests(deps, got, built)
	}

	for _, line := range proved.lines() {
		say.Printf(deps.stdout, "%s\n", line)
	}

	if todo.command != cmdCheck {
		return nil
	}

	return proved.verdict()
}

// verdict is nil only when at least one proof was checked and none was left out.
func (p proofSet) verdict() error {
	switch {
	case p.unknown != nil:
		return fmt.Errorf("%w for certain. %s", errUnproved, p.unknown.next)
	case p.none():
		return fmt.Errorf("%w: there is no Rattle library or program to prove. "+
			"Run rtly test to run the tests", errNothing)
	case len(p.checked) == 0:
		return fmt.Errorf("%w: every proof here is left out of the build. %s", errNothing, p.step())
	case len(p.left) > 0:
		return fmt.Errorf("%w: see the targets above. %s", errUnproved, p.step())
	default:
		return nil
	}
}

func sayTests(deps env, got ran, built *buildRecord) {
	switch {
	case got.code == bazelNoTests:
		say.Printf(deps.stdout, "Bazel ran no tests (none, or all filtered out). It built.\n")

		return
	case len(built.passed) == 0:
		say.Printf(deps.stdout, "Bazel reported success, but rtly cannot count the tests.\n")
	default:
		say.Printf(deps.stdout, "Passed: %s passed.\n", testCount(len(built.passed)))
	}

	if len(built.flaky) > 0 {
		say.Printf(
			deps.stdout,
			"Flaky, passed only on a retry: %s\n",
			strings.Join(built.flaky, ", "),
		)
	}

	if len(built.skipped) > 0 {
		say.Printf(deps.stdout, "Not run: %s\n", strings.Join(built.skipped, ", "))
	}
}

func testCount(count int) string {
	if count == 1 {
		return "1 test"
	}

	return fmt.Sprintf("%d tests", count)
}

func sayNoSource(deps env, todo job) error {
	if todo.command == cmdCheck {
		return fmt.Errorf("%w: no %s file in %s. Add one, or name the folder that holds them",
			errNothing, anttSuffix, todo.root)
	}

	say.Printf(deps.stdout, "This project has no AnTT source and no Bazel targets, "+
		"so there is nothing to test.\n")

	return nil
}

func sayAnttPassed(deps env, todo job, got ran) error {
	switch {
	case len(todo.extra) > 0:
		say.Printf(deps.stdout, "antt accepted it. With your antt arguments, "+
			"rtly cannot tell which proofs were checked.\n")

		if todo.command == cmdCheck {
			return fmt.Errorf("%w for certain. Run rtly check without antt arguments", errUnproved)
		}
	case !someAdmitted.MatchString(got.out):
		return fmt.Errorf("%w: antt admitted no declaration. Write one in an .antt file, "+
			"then run rtly %s again", errNothing, todo.command)
	case todo.command == cmdTest:
		say.Printf(deps.stdout,
			"Passed: antt checked the proofs. Without Bazel there are no other tests.\n")
	default:
		say.Printf(deps.stdout, "Proofs hold: antt checked the project.\n")
	}

	return nil
}

// answer is the report of rtly test --json and rtly check --json.
type answer struct {
	// said holds rtly's own warnings.
	said   *strings.Builder
	root   string
	report goals.Report
	// ran is set once the compiler or Bazel said something.
	ran bool
}

// answerWriter carries the answer along with where the words go.
type answerWriter struct {
	io.Writer

	answer *answer
}

// answered is nil without --json.
func answerOfRun(deps env) *answer {
	if out, ok := deps.stdout.(answerWriter); ok {
		return out.answer
	}

	return nil
}

func (a *answer) antt(extra []string, err error) {
	if err == nil && len(extra) == 0 {
		a.proved(proofSet{
			why: nil, files: nil, unknown: nil, checked: []string{everything}, left: nil,
		})
	}
}

func (a *answer) read(out string) {
	if a == nil {
		return
	}

	a.ran, a.report.Raw = true, out
	a.report.Goals, a.report.Errors = goals.Read(out)
}

func (a *answer) cutShort() {
	if a != nil {
		a.report.CutOff = true
	}
}

const nothingChecked = "nothing was checked"

func (a *answer) proved(proved proofSet) {
	if a == nil || proved.unknown != nil {
		return
	}

	a.report.Targets, a.report.Complete = proved.checked, true
	a.report.Left = proved.left

	switch {
	case len(proved.checked) > 0:
	case len(proved.left) > 0:
		a.report.Nothing = nothingChecked
	default:
		a.report.Nothing = nothingChecked + ", as there is no Rattle library or program here"
	}
}

func (a *answer) timed(built *buildRecord) {
	if a != nil {
		a.report.CheckTimes = built.checkTimes(a.report.At, a.report.Targets)
	}
}

// narrowedTo names the files a narrowed build checked, so that no other file counts as checked.
func (a *answer) narrowedTo(read *readArgs, proved proofSet) {
	if a != nil && read.proofsOnly && a.report.Complete {
		a.report.Files = proved.checkedFiles()
	}
}

// tested adds the test targets as Bazel's record and summary say each ended.
func (a *answer) tested(command, out, events string) {
	if a == nil || command != cmdTest {
		return
	}

	add := func(target, output string, state goals.State) {
		a.report.Tests = append(a.report.Tests, goals.Test{
			Target: target, Name: "", Output: output, Took: 0, State: state,
		})
	}

	for _, target := range readRecord(events).passed {
		add(target, "", goals.Checked)
	}

	found := results(out)
	for _, target := range slices.Concat(found["FAILED"], found["TIMEOUT"]) {
		add(target, failedLines(out), goals.Failed)
	}
}

func (a *answer) send(out io.Writer, deps env) {
	if !a.ran {
		return
	}

	err := goals.Save(a.root, &a.report)
	if err != nil {
		deps.errlog.Printf("Warning: %s", err)
	}

	var reply bytes.Buffer

	err = printJSON(&reply, a.report.Printed())
	if err == nil {
		_, err = io.WriteString(out, laidOut(reply.Bytes(), a.said.String()))
	}

	if err != nil {
		deps.errlog.Printf("Warning: %s", err)
	}
}

// failure shows what went wrong and says which kind it is and what to do next.
func failure(deps env, todo job, shown string, kind error, where string) error {
	say.Printf(deps.stdout, "%s\n", strings.TrimSpace(shown))

	return fmt.Errorf("%w%s. Fix it, then run rtly %s again", kind, where, todo.command)
}

// unclear shows the end of the output and how to see the rest, where no error stands out.
func unclear(got ran, argv []string) string {
	tail := strings.ToValidUTF8(got.out[max(0, len(got.out)-stderrTail):], "")

	return tail + "\nTo see all of the output, run: " +
		pasted(argv)
}

// pasted is argv as a shell takes it, without the record rtly asked Bazel for.
func pasted(argv []string) string {
	words := make([]string, 0, len(argv))

	for _, word := range argv {
		if strings.HasPrefix(word, eventsFlag) || word == allActions {
			continue
		}

		if strings.ContainsAny(word, " \t\n'\"$`\\()&;|<>*?#!{}[]") {
			word = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
		}

		words = append(words, word)
	}

	return strings.Join(words, " ")
}

func bazelFailed(deps env, todo job, got ran, argv []string) error {
	if got.code != bazelBuildFailed && got.code != bazelTestsFailed {
		answerOfRun(deps).cutShort()
	}

	switch got.code {
	case bazelBuildFailed:
		return buildFailed(deps, todo, got, argv)
	case bazelTestsFailed:
		return testsFailed(deps, todo, got, argv)
	case bazelBadCommand:
		say.Printf(deps.stdout, "%s\n", errorsIn(got, argv))

		if len(todo.extra) == 0 {
			return usageError("Bazel refused the command: check your .bazelrc")
		}

		return usageError("Bazel refused the command: check what follows --")
	case bazelStopped:
		return errStopped
	default:
		return failure(deps, todo, unclear(got, argv), errBuild,
			fmt.Sprintf(": Bazel ended with exit %d", got.code))
	}
}

func errorsIn(got ran, argv []string) string {
	found := bazelError.FindAllString(got.out, errorLines)
	if len(found) == 0 {
		return unclear(got, argv)
	}

	return strings.Join(found, "\n")
}

func buildFailed(deps env, todo job, got ran, argv []string) error {
	block := claims.FirstError(got.out)

	shown := block
	if shown == "" {
		shown = unclear(got, argv)
	}

	// A checking step also fails for want of disk or memory, with no error of the compiler's.
	if target := proofStep.FindStringSubmatch(got.out); target != nil && block != "" {
		return failure(deps, todo, shown, errProof, " in "+target[1])
	}

	where := ""
	if target := failedStep.FindStringSubmatch(got.out); target != nil {
		where = " in " + target[1]
	}

	if strings.Contains(got.out, diskFullText) {
		where += ": the disk is full"
	}

	return failure(deps, todo, shown, errBuild, where)
}

func testsFailed(deps env, todo job, got ran, argv []string) error {
	found := results(got.out)
	failed := slices.Concat(found["FAILED"], found["TIMEOUT"])

	shown := failedLines(got.out)
	if shown == "" {
		shown = unclear(got, argv)
	}

	where := ""
	if len(failed) > 0 {
		where = " in " + strings.Join(failed[:min(len(failed), namesShown)], ", ")
	}

	return failure(deps, todo, shown, errTests, where)
}

// failedLines are the end of the first failed test's log and the lines that name the failed tests.
func failedLines(out string) string {
	var shown []string

	if found := testLog.FindStringSubmatch(out); found != nil {
		lines := strings.Split(found[1], "\n")
		shown = lines[max(0, len(lines)-logLines):]
	}

	for _, line := range testResult.FindAllStringSubmatch(out, -1) {
		if line[resultState] == "FAILED" || line[resultState] == "TIMEOUT" {
			shown = append(shown, line[0])
		}
	}

	return strings.Join(shown, "\n")
}

func anttFailed(deps env, todo job, got ran, argv []string) error {
	shown := claims.FirstError(got.out)
	if shown == "" {
		shown = unclear(got, argv)
	}

	switch got.code {
	case anttRefused:
		return failure(deps, todo, shown, errAnttRefused, "")
	case anttBadCall:
		if len(todo.extra) == 0 {
			return failure(deps, todo, shown, errAnttProject, "")
		}

		say.Printf(deps.stdout, "%s\n", strings.TrimSpace(shown))

		return usageError("antt was called wrongly: check what follows --")
	case anttCannotSay:
		return failure(deps, todo, shown, errAnttUnsure, "")
	default:
		answerOfRun(deps).cutShort()

		return failure(deps, todo, shown, errBuild,
			fmt.Sprintf(": antt ended with exit %d", got.code))
	}
}

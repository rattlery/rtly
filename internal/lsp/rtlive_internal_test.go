package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	liveSource = "#![dialect(Rust)]\n\npub fn low_half(x: u32) -> u32\n{\n    x % 65536\n}\n"
	typedWrong = "#![dialect(Rust)]\n\npub fn low_half(x: u32) -> u32\n{\n    let y: u32 = true;\n    x\n}\n"
	typingOn   = `{"check":{"on":"typing"}}`
	typedText  = "typed"
	liveName   = "low_half"
	theorem    = `{"targets":[{"id":1,"label":"//:p"},{"id":2,"label":"//:p.tests"}],"actions":[
{"targetId":2,"arguments":["rattle","theorem","--crate-name","p","--tests","--output","p.tests.theorem","src/lib.rt"]},
{"targetId":1,"arguments":["rattle","theorem","--crate-name","p","--output","p.theorem","--untracked","src/lib.rt"]}]}`
)

var errFailed = errors.New("exit status 1")

type liveRun struct {
	*trusting

	live *live
	// said is what each Bazel verb prints to fail, and trial what a trial prints.
	said   map[string]string
	during func()
	source string
	copies string
	trial  string
	inCopy string
	// ran holds the Bazel verbs, and lines the trials.
	ran, lines []string
}

func newLiveRun(t *testing.T) *liveRun {
	t.Helper()

	out := &liveRun{
		trusting: newTrusting(t, `{"trusted":true}`), said: map[string]string{}, live: nil,
		during: nil, source: "", copies: "", trial: "", inCopy: "", ran: nil, lines: nil,
	}
	out.source = filepath.Join(out.project, "src", heldFile)
	out.copies = t.TempDir()

	put(t, filepath.Join(out.project, moduleName), "module(name = \"p\")\n")
	put(t, filepath.Join(out.project, buildName), "")
	put(t, out.source, liveSource)

	out.live = newLive(out.server, out.found)
	out.live.parent = func() (string, error) { return out.copies, nil }
	t.Cleanup(out.live.close)
	out.live.bazel = func(_ context.Context, dir string, args ...string) (printed, error) {
		out.ran = append(out.ran, strings.Join(args, " "))

		out.inCopy = readText(t, filepath.Join(dir, "src", heldFile))

		if out.during != nil {
			out.during()
		}

		if said := out.said[args[0]]; said != "" {
			return printed{out: nil, said: []byte(said)}, errFailed
		}

		if args[0] == "aquery" {
			return printed{out: []byte(theorem), said: nil}, nil
		}

		return printed{out: []byte(dir + "\n"), said: nil}, nil
	}
	out.live.prove = func(_ context.Context, _ string, _, line []string) ([]byte, error) {
		out.lines = append(out.lines, strings.Join(line, " "))

		if out.trial != "" {
			return []byte(out.trial), errFailed
		}

		return nil, nil
	}

	return out
}

func readText(t *testing.T, name string) string {
	t.Helper()

	text, err := os.ReadFile(name) //nolint:gosec // a file of the test's own folders
	if err != nil {
		t.Fatal(err)
	}

	return string(text)
}

func sample(t *testing.T, name string) string {
	t.Helper()

	return readText(t, filepath.Join("testdata", "live", name))
}

func (r *liveRun) edit(text string) {
	r.server.mu.Lock()
	defer r.server.mu.Unlock()

	uri := fileURI(r.source)
	r.server.open[uri] = Document{URI: uri, Path: r.source, Text: text, Version: 2}
}

func (r *liveRun) choose(options string) {
	r.server.choose(json.RawMessage(options))
}

// typed edits the file and gives what the editor was sent once the pause passed.
func (r *liveRun) typed(text string) string {
	r.said0()
	r.edit(text)
	r.live.listen(methodChange, r.source)

	return r.said0()
}

func (r *liveRun) said0() string {
	r.server.work.Wait()
	r.server.flush()

	out := r.trusting.said.String()
	r.trusting.said.Reset()

	return out
}

func (r *liveRun) untouched(t *testing.T) {
	t.Helper()

	if text := readText(t, r.source); text != liveSource {
		t.Errorf("the project changed: %q", text)
	}

	r.live.close()

	for _, folder := range []string{r.copies, r.project} {
		entries, err := os.ReadDir(folder)
		if err != nil && (folder != r.copies || !errors.Is(err, fs.ErrNotExist)) {
			t.Fatal(err)
		}

		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}

		want := []string{"BUILD.bazel", moduleName, heldFile, "rtly.toml", "src"}
		if folder == r.copies {
			want = []string{}
		}

		if !slices.Equal(names, want) {
			t.Errorf("%s holds %v, want %v", folder, names, want)
		}
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestTypingShowsTheCompilersErrorsOfUnsavedText(t *testing.T) {
	for name, one := range map[string]struct {
		message string
		line    string
	}{
		"type-error.txt":   {"expected `u32`, found `bool`", `"line":5`},
		"syntax-error.txt": {"expected an expression", `"line":4`},
	} {
		run := newLiveRun(t)
		run.choose(typingOn)
		run.said["build"] = sample(t, name)

		got := run.typed(typedWrong)
		if !strings.Contains(got, one.message) || !strings.Contains(got, one.line) {
			t.Errorf("%s: %s", name, got)
		}

		want := "build --output_groups=code --norun_validations --keep_going //:all"
		if run.inCopy != typedWrong || !slices.Equal(run.ran, []string{want}) {
			t.Errorf("%s: ran %v on %q", name, run.ran, run.inCopy)
		}

		if len(run.found.roots) != 0 {
			t.Error("typing marked the project as checked")
		}

		run.untouched(t)

		delete(run.said, "build")

		if got := run.typed(liveSource); !strings.Contains(got, `"diagnostics":[]`) {
			t.Errorf("the error stayed: %s", got)
		}
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestTypingThrowsAwayTheResultOfAnEditedText(t *testing.T) {
	run := newLiveRun(t)
	run.choose(typingOn)
	run.said["build"] = sample(t, "type-error.txt")
	run.during = func() { run.edit(liveSource + "\n") }

	if got := run.typed(typedWrong); strings.Contains(got, "expected") {
		t.Error(got)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestTypingStartsNothingUnlessChosenAndTrusted(t *testing.T) {
	run := newLiveRun(t)

	for _, options := range []string{
		`{}`, `{"check":{"on":"save"}}`, `{"check":{"on":"demand"}}`, `{"check":{"on":"off"}}`,
	} {
		run.choose(options)
		run.typed(typedWrong)
	}

	run.choose(typingOn)
	run.found.can = func(string) Can {
		return Can{Trusted: false, Offline: false, Linux: true, Toolchain: false}
	}
	run.typed(typedWrong)

	if len(run.ran) != 0 {
		t.Error(run.ran)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestTypingStillChecksOnSave(t *testing.T) {
	run := newLiveRun(t)
	run.choose(typingOn)
	run.found.listen(methodSave, run.source)
	run.server.work.Wait()

	if len(run.runs) != 1 {
		t.Error(run.runs)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestAProjectTooBigToCopyIsSaidOnce(t *testing.T) {
	run := newLiveRun(t)
	run.choose(typingOn)

	big := filepath.Join(run.project, "data.bin")
	put(t, big, "")

	err := os.Truncate(big, mostBytes+1)
	if err != nil {
		t.Fatal(err)
	}

	first, second := run.typed(typedWrong), run.typed(liveSource)
	if !strings.Contains(first, "too big to copy") || strings.Contains(second, "too big") {
		t.Errorf("%s / %s", first, second)
	}

	if len(run.ran) != 0 {
		t.Error(run.ran)
	}
}

func TestTheCopyLinksTheToolchainFolderAndNeverWritesThroughIt(t *testing.T) {
	t.Parallel()

	project, into := t.TempDir(), t.TempDir()
	put(t, filepath.Join(project, ".rtly", "rattle", "a.rt"), "disk")
	put(t, filepath.Join(project, "bazelish.rt"), "disk")

	_, err := privateCopy(
		project,
		into,
		map[string]string{".rtly/rattle/a.rt": typedText, "new.rt": typedText},
		nil,
	)
	if err != nil {
		t.Skip("no links here: " + err.Error())
	}

	kept := readText(t, filepath.Join(project, ".rtly", "rattle", "a.rt"))
	added := readText(t, filepath.Join(into, "new.rt"))

	if kept != "disk" || added != typedText {
		t.Errorf("%q %q", kept, added)
	}
}

func (r *liveRun) ask(t *testing.T, query string, line int) (functionSaid, error) {
	t.Helper()

	args := fileArgs(fileURI(r.source))
	args.Query, args.Limit = query, line

	raw, err := json.Marshal(commandParams{
		Command: commandCheckFunction, Arguments: []CommandArgs{args},
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := r.live.function(t.Context(), raw)
	if err != nil {
		return functionSaid{}, err
	}

	said, ok := got.(functionSaid)
	if !ok {
		t.Fatalf("%v", got)
	}

	return said, nil
}

//nolint:paralleltest // newTrusting sets the environment
func TestCheckThisFunctionTriesOneFunctionAlone(t *testing.T) {
	run := newLiveRun(t)

	said, err := run.ask(t, "low_half", 0)
	if err != nil {
		t.Fatal(err)
	}

	want := "A trial of `low_half` alone found no open goal. " +
		"Nothing is marked as checked, and a full check can still fail."
	if said.Message != want || said.Function != liveName || said.Open != 0 {
		t.Errorf("%+v", said)
	}

	line := "rattle theorem --only low_half --trial --no-callees --crate-name p --output "
	if len(run.lines) != 1 || !strings.HasPrefix(run.lines[0], line) ||
		strings.Contains(run.lines[0], "--tests") {
		t.Error(run.lines)
	}

	if len(run.found.roots) != 0 {
		t.Error("the trial marked the project as checked")
	}

	run.untouched(t)
}

//nolint:paralleltest // newTrusting sets the environment
func TestCheckThisFunctionShowsItsOpenGoals(t *testing.T) {
	run := newLiveRun(t)
	run.trial = sample(t, "open-goal.txt")

	said, err := run.ask(t, "", 5)
	if err != nil {
		t.Fatal(err)
	}

	got := run.said0()
	if said.Open != 1 || !strings.Contains(said.Message, "left 1 goal open") ||
		!strings.Contains(got, "result ≤ 100") {
		t.Errorf("%+v %s", said, got)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestCheckThisFunctionSaysWhenTheCrateDoesNotCompile(t *testing.T) {
	run := newLiveRun(t)
	run.said["build"] = sample(t, "type-error.txt")

	said, err := run.ask(t, "low_half", 0)
	if err != nil {
		t.Fatal(err)
	}

	if said.Errors != 1 || !strings.Contains(said.Message, "was not tried") || len(run.lines) != 0 {
		t.Errorf("%+v %v", said, run.lines)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestCheckThisFunctionKeepsCompilerTextOutOfItsWords(t *testing.T) {
	const link = "[open me](command:workbench.action.reloadWindow)"

	run := newLiveRun(t)
	run.trial = link

	_, err := run.ask(t, "low_half", 0)
	if err == nil || err.Error() != errTrial.Error() {
		t.Error(err)
	}

	sent := run.said0()
	if !strings.Contains(sent, "window/logMessage") || !strings.Contains(sent, "open me") ||
		strings.Contains(sent, "window/showMessage") {
		t.Error(sent)
	}

	run.trial = "error: " + link

	said, err := run.ask(t, "low_half", 0)
	if err != nil || strings.Contains(said.Message, "open me") {
		t.Error(said, err)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestCheckThisFunctionNamesTheOthersTheCompilerTakes(t *testing.T) {
	run := newLiveRun(t)
	run.edit(liveSource + "\npub fn low_half_of(x: u32) -> u32\n{\n    x\n}\n")

	said, err := run.ask(t, "low_half", 3)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(said.Also, []string{"low_half_of"}) ||
		!strings.Contains(said.Message, "also tried low_half_of") {
		t.Errorf("%+v", said)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestCheckThisFunctionRunsNothingWhereItMayNot(t *testing.T) {
	run := newLiveRun(t)

	_, err := run.ask(t, "gone", 0)
	if err == nil || err.Error() != noFunction {
		t.Error(err)
	}

	run.found.can = func(string) Can {
		return Can{Trusted: false, Offline: false, Linux: true, Toolchain: true}
	}

	_, err = run.ask(t, "low_half", 0)
	if err == nil || !strings.HasPrefix(err.Error(), noCheckTrust) || len(run.ran) != 0 {
		t.Error(err, run.ran)
	}
}

func TestOneErrorShowsOnce(t *testing.T) {
	t.Parallel()

	said := func(message string, line int) json.RawMessage {
		raw, err := json.Marshal(Diagnostic{
			Code:     "",
			Source:   DiagnosticName,
			Message:  message,
			Severity: severityError,
			Range: Range{
				Start: Position{Line: line, Character: 0},
				End:   Position{Line: line, Character: 1},
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		return raw
	}

	got := eachOnce(map[string][]json.RawMessage{
		sourceSyntax: {said("fast reader", 3), said("elsewhere", 9)},
		sourceCheck:  {said("compiler", 3), said("older", 4)},
		sourceTyping: {said("compiler", 3)},
	})

	want := []json.RawMessage{said("older", 4), said("elsewhere", 9), said("compiler", 3)}
	if !slices.EqualFunc(
		got,
		want,
		func(a, b json.RawMessage) bool { return string(a) == string(b) },
	) {
		t.Errorf("%s", got)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestCheckThisFunctionShowsItsProgressAndAnswersACancel(t *testing.T) {
	run := newLiveRun(t)
	args := fileArgs(fileURI(run.source))
	args.Query = liveName

	raw, err := json.Marshal(struct {
		commandParams

		Token int `json:"workDoneToken"`
	}{commandParams{Command: commandCheckFunction, Arguments: []CommandArgs{args}}, 7})
	if err != nil {
		t.Fatal(err)
	}

	_, err = run.live.function(t.Context(), raw)
	sent := run.said0()

	if err != nil || !strings.Contains(sent, `"token":7,"value":{"kind":"begin"`) ||
		!strings.Contains(
			sent,
			`"kind":"end"`,
		) || strings.Contains(sent, "workDoneProgress/create") {
		t.Error(err, sent)
	}

	ctx, cancel := context.WithCancel(t.Context())
	run.during = cancel
	run.server.progresses = true

	_, err = run.live.function(ctx, raw)

	var failure *Error
	if !errors.As(err, &failure) || failure.Code != codeCancelled {
		t.Error(err)
	}

	if sent := run.said0(); !strings.Contains(sent, trialCancelled) {
		t.Error(sent)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestCheckThisFunctionSaysThatAnEditStoppedIt(t *testing.T) {
	run := newLiveRun(t)
	run.server.progresses = true
	run.during = func() { run.edit(liveSource + "\n") }

	args := fileArgs(fileURI(run.source))
	args.Query = liveName

	raw, err := json.Marshal(commandParams{
		Command: commandCheckFunction, Arguments: []CommandArgs{args},
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := run.live.function(t.Context(), raw)
	sent := run.said0()

	if stopped, ok := got.(map[string]bool); err != nil || !ok || !stopped[checkStopped] ||
		!strings.Contains(
			sent,
			"workDoneProgress/create",
		) || !strings.Contains(sent, trialReplaced) {
		t.Error(got, err, sent)
	}
}

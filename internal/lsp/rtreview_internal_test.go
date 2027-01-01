package lsp

import (
	"context"
	"crypto/md5" //nolint:gosec // Bazel names an output base by this hash
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/projlock"
)

const (
	cleared  = `"diagnostics":[]`
	keptText = "kept"
)

// open has the editor hold a file under uri.
func (r *liveRun) open(uri, file, text string) {
	r.server.mu.Lock()
	defer r.server.mu.Unlock()

	r.server.open[uri] = Document{URI: uri, Path: file, Text: text, Version: 1}
}

func (r *liveRun) change(file string) string {
	r.said0()
	r.live.listen(methodChange, file)

	return r.said0()
}

func TestAnOldOpenGoalHidesNoSyntaxError(t *testing.T) {
	t.Parallel()

	said := func(message string, severity int) json.RawMessage {
		raw, err := json.Marshal(Diagnostic{
			Code:     "",
			Source:   DiagnosticName,
			Message:  message,
			Severity: severity,
			Range: Range{
				Start: Position{Line: 3, Character: 0},
				End:   Position{Line: 3, Character: 1},
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		return raw
	}

	for name, older := range map[string]struct {
		source   string
		severity int
	}{
		"saved goal":    {sourceCheck, severityOpen},
		"saved error":   {sourceCheck, severityError},
		"function goal": {sourceFunction, severityOpen},
	} {
		got := eachOnce(map[string][]json.RawMessage{
			sourceSyntax: {said("fast reader", severityError)},
			older.source: {said("older", older.severity)},
		})
		if len(got) != 2 {
			t.Errorf("%s: %s", name, got)
		}
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestSwitchingToSaveTakesTheTypingErrorAway(t *testing.T) {
	run := newLiveRun(t)
	run.choose(typingOn)
	run.said["build"] = sample(t, "type-error.txt")
	run.typed(typedWrong)
	run.choose(`{"check":{"on":"save"}}`)

	if got := run.typed(liveSource); !strings.Contains(got, cleared) {
		t.Errorf("the error stayed: %s", got)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestChoosingSaveTakesTheTypingErrorAwayAtOnce(t *testing.T) {
	run := newLiveRun(t)
	run.server.Configured = append(run.server.Configured, run.live.configured)
	run.choose(typingOn)
	run.said["build"] = sample(t, "type-error.txt")
	run.typed(typedWrong)
	run.said0()
	run.choose(`{"check":{"on":"save"}}`)

	if got := run.said0(); !strings.Contains(got, cleared) {
		t.Errorf("the error stayed: %s", got)
	}
}

// leftCopy makes the copy of a dead rtly under a second name, with the output base Bazel made.
func leftCopy(t *testing.T, dir, owner, named string) string {
	t.Helper()

	if owner == "" {
		owner = dir
	}

	if named == "" {
		sum := md5.Sum([]byte(owner)) //nolint:gosec // as Bazel names an output base
		named = hex.EncodeToString(sum[:])
	}

	base := filepath.Join(t.TempDir(), named)
	out := filepath.Join(base, "execroot", "_main", outLink)
	put(t, filepath.Join(dir, "a.rt"), typedText)
	put(t, filepath.Join(out, "built"), "")
	put(t, filepath.Join(base, "server", "server.pid.txt"), "41\n")
	put(t, dir+".lock", "")

	put(t, filepath.Join(base, "DO_NOT_BUILD_HERE"), owner)

	err := os.Symlink(out, filepath.Join(dir, outLink))
	if err != nil {
		t.Skip("no links here:", err)
	}

	return base
}

func there(path string) bool {
	_, err := os.Lstat(path) //nolint:gosec // a folder of the test

	return err == nil
}

//nolint:paralleltest // newTrusting sets the environment
func TestACopyThatCouldNotBeRemovedIsTriedAgain(t *testing.T) {
	run := newLiveRun(t)
	dir := filepath.Join(run.copies, "0123456789abcdef")
	put(t, filepath.Join(dir, "a.rt"), typedText)
	put(t, dir+".lock", "")

	run.live.removeAll = func(string) error { return errFailed }
	run.live.sweep(t.Context())

	if !there(dir+".lock") || !there(dir) {
		t.Fatal("forgotten")
	}

	run.live.removeAll = os.RemoveAll
	run.live.sweep(t.Context())

	if there(dir+".lock") || there(dir) {
		t.Error("not tried again")
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestTheOutputBaseOfASecondCopyGoesWithIt(t *testing.T) {
	run := newLiveRun(t)
	dir := filepath.Join(run.copies, "0123456789abcdef-7")
	base := leftCopy(t, dir, "", "")

	run.live.alive = func(pid string) bool { return pid == "41" }
	run.live.sweep(t.Context())

	if !there(base) || !there(dir+".lock") || there(filepath.Join(dir, "a.rt")) {
		t.Fatal("with its server running", there(base), there(dir+".lock"))
	}

	run.live.alive = func(string) bool { return false }
	run.live.sweep(t.Context())

	if there(base) || there(dir) || there(dir+".lock") {
		t.Error("left", there(base), there(dir), there(dir+".lock"))
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestAnOutputBaseOfAnotherWorkspaceStays(t *testing.T) {
	run := newLiveRun(t)
	dir := filepath.Join(run.copies, "0123456789abcdef-7")
	base := leftCopy(t, dir, t.TempDir(), "")

	run.live.alive = func(string) bool { return false }
	run.live.sweep(t.Context())

	if !there(base) || there(dir) {
		t.Error(there(base), there(dir))
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestAnOutputBaseWithAFixedNameStays(t *testing.T) {
	run := newLiveRun(t)
	dir := filepath.Join(run.copies, "0123456789abcdef-7")
	base := leftCopy(t, dir, "", "base")

	run.live.alive = func(string) bool { return false }
	run.live.sweep(t.Context())

	if !there(base) || there(dir) {
		t.Error(there(base), there(dir))
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestAnErrorElsewhereStaysWhileItsTextIsUnchanged(t *testing.T) {
	run := newLiveRun(t)
	other := filepath.Join(run.project, "b", "other.rt")
	put(t, filepath.Join(run.project, "b", buildName), "")
	put(t, other, liveSource)
	run.choose(typingOn)
	run.said["build"] = sample(t, "type-error.txt")
	run.typed(typedWrong)
	delete(run.said, "build")
	run.open(fileURI(other), other, liveSource+"\n")

	if got := run.change(other); strings.Contains(got, cleared) {
		t.Errorf("the error of an unchanged file went: %s", got)
	}

	if got := run.typed(liveSource); !strings.Contains(got, cleared) {
		t.Errorf("the mended error stayed: %s", got)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestAnErrorIsClearedUnderTheNameItWasShownBy(t *testing.T) {
	run := newLiveRun(t)
	run.choose(typingOn)
	run.said["build"] = sample(t, "type-error.txt")
	uri := strings.Replace(fileURI(run.source), "/src/", "/%73rc/", 1)
	run.open(uri, run.source, typedWrong)

	if got := run.change(run.source); !strings.Contains(got, uri) {
		t.Fatal(got)
	}

	run.said0()
	run.live.listen(methodClose, run.source)

	if got := run.said0(); !strings.Contains(got, uri) || !strings.Contains(got, cleared) {
		t.Errorf("not cleared: %s", got)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestTheTextTypedIntoAnEmptyFileIsCompiled(t *testing.T) {
	run := newLiveRun(t)
	put(t, run.source, "")
	run.choose(typingOn)
	run.typed(typedWrong)

	if run.inCopy != typedWrong {
		t.Errorf("compiled %q", run.inCopy)
	}
}

func copyName(root string) string {
	sum := sha256.Sum256([]byte(root))

	return hex.EncodeToString(sum[:keyBytes])
}

//nolint:paralleltest // newTrusting sets the environment
func TestWhatAKilledRunLeftStopsNoLaterCopy(t *testing.T) {
	run := newLiveRun(t)
	name := copyName(run.project)
	put(t, filepath.Join(run.copies, name, "src", heldFile), typedWrong)
	put(
		t,
		filepath.Join(run.copies, name+"-"+strconv.Itoa(os.Getpid()), "src", heldFile),
		typedWrong,
	)

	_, err := run.ask(t, liveName, 0)
	if err != nil {
		t.Error(err)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestOnlyWhatADeadRtlyLeftIsSwept(t *testing.T) {
	run := newLiveRun(t)

	const (
		dead, held, foreign = "0123456789abcdef-7", "fedcba9876543210", "00112233445566aa"
		foreignName         = "mine"
	)

	for _, name := range []string{dead, held, foreign, foreignName} {
		put(t, filepath.Join(run.copies, name, "a.rt"), typedText)
	}

	put(t, filepath.Join(run.copies, dead+".lock"), "")

	release, ok := projlock.Hold(filepath.Join(run.copies, held+".lock"), lockCommand)
	if !ok {
		t.Fatal("no lock")
	}

	defer release(true)

	run.live.sweep(t.Context())

	for name, stays := range map[string]bool{dead: false, held: true, foreign: true, foreignName: true} {
		_, err := os.Stat(filepath.Join(run.copies, name, "a.rt"))
		if (err == nil) != stays {
			t.Error(name, err)
		}
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestWhatTypingNoLongerNeedsIsNotWrittenAgain(t *testing.T) {
	run := newLiveRun(t)
	put(t, filepath.Join(run.project, "src", "other.rt"), "disk")
	run.choose(typingOn)

	long := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

	var seen []time.Time

	run.during = func() {
		found, err := filepath.Glob(filepath.Join(run.copies, "*", "src", "other.rt"))
		if err != nil || len(found) != 1 {
			t.Fatal(found, err)
		}

		info, err := os.Stat(found[0])
		if err == nil {
			seen = append(seen, info.ModTime())
			err = os.Chtimes(found[0], long, long)
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	run.typed(typedWrong)
	run.typed(typedWrong + "\n")

	if len(seen) != 2 || !seen[1].Equal(long) {
		t.Error("written again: ", seen)
	}

	left, err := filepath.Glob(filepath.Join(run.copies, "*", "src", heldFile))
	if err != nil || len(left) != 0 {
		t.Error("the unsaved text stayed: ", left, err)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestSourceFilesCountTowardsTheSizeLimit(t *testing.T) {
	run := newLiveRun(t)
	run.choose(typingOn)

	big := filepath.Join(run.project, "src", "big.rt")
	put(t, big, "")

	err := os.Truncate(big, mostBytes+1)
	if err != nil {
		t.Fatal(err)
	}

	got := run.typed(typedWrong)
	if !strings.Contains(got, "too big to copy") || len(run.ran) != 0 {
		t.Errorf("%v %.300s", run.ran, got)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestTheClientsOwnProgressTokenCancelsCheckThisFunction(t *testing.T) {
	for _, token := range []string{`7`, `"mine"`} {
		run := newLiveRun(t)
		args := fileArgs(fileURI(run.source))
		args.Query = liveName

		raw, err := json.Marshal(struct {
			commandParams

			Token json.RawMessage `json:"workDoneToken"`
		}{
			commandParams{Command: commandCheckFunction, Arguments: []CommandArgs{args}},
			json.RawMessage(token),
		})
		if err != nil {
			t.Fatal(err)
		}

		run.during = func() {
			run.server.notified(&message{
				ID:     nil,
				Method: "window/workDoneProgress/cancel",
				Params: json.RawMessage(`{"token":` + token + `}`),
			})
		}

		_, err = run.live.function(context.Background(), raw)

		var failure *Error
		if !errors.As(err, &failure) || failure.Code != codeCancelled {
			t.Error(token, err)
		}
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestCheckThisFunctionWritesThroughNoLinkOfTheProject(t *testing.T) {
	run := newLiveRun(t)
	outside := t.TempDir()
	put(t, filepath.Join(outside, "inputs.bzl"), keptText)

	err := os.Symlink(outside, filepath.Join(run.project, "rtly_aspect_tmp"))
	if err != nil {
		t.Skip("no links here: " + err.Error())
	}

	run.live.prove = func(_ context.Context, _ string, _, line []string) ([]byte, error) {
		at := slices.Index(line, "--output")
		put(t, line[at+1], "theorem")

		return nil, nil
	}

	_, err = run.ask(t, liveName, 0)
	if err != nil {
		t.Error(err)
	}

	entries, err := os.ReadDir(outside)
	if err != nil {
		t.Fatal(err)
	}

	if len(entries) != 1 || readText(t, filepath.Join(outside, "inputs.bzl")) != keptText {
		t.Error("written outside the copy: ", entries)
	}
}

//nolint:paralleltest // newTrusting sets the environment
func TestCheckThisFunctionShowsTheErrorsOfOtherFiles(t *testing.T) {
	run := newLiveRun(t)
	other := filepath.Join(run.project, "src", "other.rt")
	put(t, other, typedWrong)
	run.said["build"] = strings.ReplaceAll(
		sample(t, "type-error.txt"),
		"src/lib.rt",
		"src/other.rt",
	)

	said, err := run.ask(t, liveName, 0)
	if err != nil || said.Errors != 1 {
		t.Fatal(said, err)
	}

	if got := run.said0(); !strings.Contains(got, fileURI(other)) ||
		!strings.Contains(got, "expected `u32`") {
		t.Error(got)
	}

	if got := run.typed(liveSource); !strings.Contains(got, cleared) {
		t.Errorf("the old result stayed: %s", got)
	}
}

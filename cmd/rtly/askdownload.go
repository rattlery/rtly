package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/progress"
	"github.com/rattlery/rtly/internal/say"
)

type (
	// unaskedKey marks a run whose flags say that no one answers questions.
	unaskedKey  struct{}
	waitNoteKey struct{}
)

const (
	yesPerm = 0o600
	wordYes = "yes"
)

//nolint:gochecknoglobals // tests fake a console
var downloadTerminal = atTerminal

// answerWait is how long a terminal may stay silent before it counts as one nobody sits at.
//
//nolint:gochecknoglobals // tests shorten it
var answerWait = time.Minute

// closedWait lets the signal of a Ctrl-C arrive, since Windows ends the read first.
const closedWait = 200 * time.Millisecond

// watched starts the note on a slow hub and keeps its stop where a question can use it.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func watched(ctx context.Context, name string, stderr io.Writer) (context.Context, func()) {
	stop := sync.OnceFunc(watchHub(ctx, name, stderr))

	return context.WithValue(ctx, waitNoteKey{}, stop), stop
}

// noQuestions reads --json and --yes, which scripts pass.
func noQuestions(ctx context.Context, args []string) context.Context {
	end := slices.Index(args, "--")
	if end < 0 {
		end = len(args)
	}

	if slices.Contains(args[:end], flagJSON) || slices.Contains(args[:end], flagYes) {
		return context.WithValue(ctx, unaskedKey{}, true)
	}

	return ctx
}

// beforeDownload stops at a setting rtly cannot take, and else may ask.
func beforeDownload(ctx context.Context, deps env, root string, size int64) error {
	bad := unsettled(ctx)
	if bad != nil {
		return bad
	}

	return askToDownload(ctx, deps, root, size)
}

// askToDownload asks a person once, before rtly first downloads a toolchain unasked.
// Scripts, CI and coding agents are not asked.
func askToDownload(ctx context.Context, deps env, root string, size int64) error {
	out := deps.errlog.Writer()

	if !personThere(ctx, deps) || saidYesBefore() {
		return nil
	}

	// The note that the hub is being contacted would land on the question.
	if stop, ok := ctx.Value(waitNoteKey{}).(func()); ok {
		stop()
	}

	say.Printf(out, "No Rattle compiler was found. rtly can download Rattlery's toolchain, "+
		"the rattle compiler and its antt checker (%s unpacked), into %s.\n"+
		"To use your own build instead, set RATTLE_HOME to it. "+
		"How to build one: https://rattlery.dev/toolchain\n"+
		"Press Enter to download ours, or n to stop [Y/n] ", progress.Size(size), root)

	said := readAnswer(ctx, deps.stdin)

	stopped := ctx.Err()
	if stopped != nil {
		say.Printf(out, "\n")

		return stopped //nolint:wrapcheck // Ctrl-C, which the caller knows
	}

	if said.late {
		say.Printf(
			out,
			"\nNo answer in %d seconds, so rtly goes on as in a script and downloads ours. "+
				"This is not kept as a yes.\n",
			int(answerWait.Seconds()),
		)

		return nil
	}

	answer := strings.ToLower(strings.TrimSpace(said.line))

	// Input that ends without a word is no answer.
	if (said.err == nil && answer == "") || answer == "y" || answer == wordYes {
		rememberYes()

		return nil
	}

	// No answer of this run may send the user back to a download.
	_ = os.Setenv(agent.LocalCompilerEnv, "1") //nolint:errcheck // a fixed name and value

	return claims.ErrNoOwn
}

type typed struct {
	err  error
	line string
	// late is set when nobody answered in time.
	late bool
}

type lineRead struct {
	in  io.Reader
	got chan typed
}

// unreadLine is a read that was given up on. The next line typed belongs to whoever asks next.
//
//nolint:gochecknoglobals // one input per process
var unreadLine atomic.Pointer[lineRead]

// ranOut is the input a timed question gave up on.
//
//nolint:gochecknoglobals // one input per process
var ranOut atomic.Pointer[io.Reader]

// askPublish asks a publish question and tells whether the answer is a yes. The unfinished read of a
// question that ran out may hold a "y" that no flush reaches, so then only "yes" counts.
func askPublish(stdin io.Reader, out io.Writer, question string) (typed, bool) {
	forgetTyped(stdin)

	if left := ranOut.Load(); left == nil || *left != stdin {
		say.Printf(out, "%s? [y/N] ", question)

		line, err := readLine(stdin)

		return typed{line: line, err: err, late: false}, saidYes(line, err)
	}

	return askWholeWord(stdin, out, question)
}

func askWholeWord(stdin io.Reader, out io.Writer, question string) (typed, bool) {
	var said typed

	for range 2 {
		say.Printf(out, "%s? Type yes to publish: ", question)

		said.line, said.err = readLine(stdin)
		word := strings.ToLower(strings.TrimSpace(said.line))

		if word == wordYes && (said.err == nil || errors.Is(said.err, io.EOF)) {
			return said, true
		}

		if said.err != nil || word == "" || word == "n" || word == "no" {
			break
		}
	}

	return said, false
}

func takeUnread(stdin io.Reader) chan typed {
	left := unreadLine.Load()
	if left == nil || left.in != stdin || !unreadLine.CompareAndSwap(left, nil) {
		return nil
	}

	return left.got
}

// forgetTyped drops what was typed before a question is shown. Piped lines are answers and stay.
func forgetTyped(stdin io.Reader) {
	if !downloadTerminal(stdin) {
		return
	}

	left := unreadLine.Load()
	if left != nil && left.in == stdin && len(left.got) > 0 {
		unreadLine.CompareAndSwap(left, nil)
	}

	if file, ok := stdin.(*os.File); ok {
		flushTyped(file)
	}
}

func startRead(stdin io.Reader) chan typed {
	if left := takeUnread(stdin); left != nil {
		return left
	}

	got := make(chan typed, 1)

	go func() {
		line, err := scanLine(stdin)
		got <- typed{line: line, err: err, late: false}
	}()

	return got
}

// readAnswer reads one line, and gives up on Ctrl-C or after answerWait.
func readAnswer(ctx context.Context, stdin io.Reader) typed {
	got := startRead(stdin)

	timer := time.NewTimer(answerWait)
	defer timer.Stop()

	select {
	case <-ctx.Done():
	case <-timer.C:
		ranOut.Store(&stdin)
	case said := <-got:
		if said.err != nil && said.line == "" {
			select {
			case <-ctx.Done():
			case <-time.After(closedWait):
			}
		}

		return said
	}

	unreadLine.Store(&lineRead{in: stdin, got: got})

	return typed{line: "", err: nil, late: true}
}

func personThere(ctx context.Context, deps env) bool {
	if ctx.Value(unaskedKey{}) != nil || underCI(os.Getenv) || agent.AI(os.Getenv) {
		return false
	}

	return downloadTerminal(deps.stdin) && downloadTerminal(say.Raw(deps.errlog.Writer()))
}

func yesFile() (string, error) {
	config, err := os.UserConfigDir()

	return filepath.Join(config, noticeDir, "toolchain-yes"), err
}

func saidYesBefore() bool {
	path, err := yesFile()
	if err != nil {
		return false
	}

	_, err = os.Stat(path)

	return err == nil
}

// rememberYes keeps the answer. One that cannot be kept is asked for again.
func rememberYes() {
	path, err := yesFile()
	if err != nil || os.MkdirAll(filepath.Dir(path), noticeDirPerm) != nil {
		return
	}

	_ = os.WriteFile(path, nil, yesPerm) //nolint:errcheck // asked again if not kept
}

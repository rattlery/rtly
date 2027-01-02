package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch"
)

// relayedEnv tells a child that the server takes what it warns, not a person.
const relayedEnv = "RTLY_OUTPUT_RELAYED"

// Relaying marks the run of an rtly that a server started.
func Relaying(ctx context.Context) context.Context {
	if os.Getenv(relayedEnv) == "" {
		return ctx
	}

	return fetch.Relayed(ctx)
}

const (
	pipeWait   = 5 * time.Second
	replyLimit = 16 << 20
	saidLimit  = 64 << 10
)

var (
	errNoReply = errors.New("rtly gave no answer")
	errTooLong = errors.New("the answer is over 16 MiB, too long to pass on")
)

// Child runs rtly itself for what writes or takes long, so that it can be cancelled.
type Child struct {
	// env is one variable more for the child in dir, none when empty.
	env   func(dir string) string
	leave <-chan struct{}
	// Program is the rtly to run.
	Program string
	grace   time.Duration
}

// Run runs one command with --json in a project folder. The reply of a failed command is a
// reply too, since it says what went wrong.
func (c Child) Run(ctx context.Context, dir string, args ...string) (json.RawMessage, error) {
	run := c.command(ctx, dir, args)
	err := run.cmd.Run()

	if ctx.Err() != nil {
		return nil, fmt.Errorf("rtly %s: %w", args[0], ctx.Err())
	}

	return answerOf(args[0], run, err)
}

// Write runs a command that changes the project. A killed add or update leaves rtly.toml and
// rtly.lock out of step, so a cancel only ends a child that still waits for another rtly. One that
// goes on long after the editor left is told to stop, and killed if it does not.
func (c Child) Write(ctx context.Context, dir string, args ...string) (json.RawMessage, error) {
	run := c.command(context.WithoutCancel(ctx), dir, args)
	run.cmd.Env = append(run.cmd.Environ(), closeCancelsEnv+"=1")

	stdin, err := run.cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("rtly %s: %w", args[0], err)
	}

	err = run.cmd.Start()
	if err != nil {
		return nil, fmt.Errorf("rtly %s: %w", args[0], err)
	}

	stop := context.AfterFunc(ctx, func() { order(stdin, orderGiveUp) })
	defer stop()

	ended := make(chan struct{})
	go c.endWhenLeft(ended, stdin, run.cmd.Process)

	err = run.cmd.Wait()

	close(ended)

	gaveUp := []byte(ErrStoppedWaiting.Error())
	if ctx.Err() != nil &&
		(bytes.Contains(run.out.kept, gaveUp) || bytes.Contains(run.said.kept, gaveUp)) {
		return nil, fmt.Errorf("rtly %s: %w", args[0], ctx.Err())
	}

	answer, err := answerOf(args[0], run, err)
	if err != nil {
		// Its own words, also after a cancel that came too late to stop it.
		return nil, &Error{Code: codeInternal, Message: err.Error()}
	}

	return answer, nil
}

func (c Child) endWhenLeft(ended <-chan struct{}, stdin io.Writer, child *os.Process) {
	select {
	case <-ended:
		return
	case <-c.leave:
	}

	order(stdin, orderStop)

	select {
	case <-ended:
	case <-time.After(c.grace):
		_ = child.Kill() //nolint:errcheck // it may have ended
	}
}

func order(stdin io.Writer, word string) {
	_, _ = io.WriteString(stdin, word) //nolint:errcheck // the child may be gone
}

type process struct {
	cmd       *exec.Cmd
	out, said *tail
}

func (c Child) command(ctx context.Context, dir string, args []string) process {
	line := slices.Insert(slices.Clone(args), 1, "--json")

	//nolint:gosec // rtly's own path
	cmd := exec.CommandContext(ctx, c.Program, line...)
	out := &tail{kept: nil, limit: replyLimit, lost: false}
	said := &tail{kept: nil, limit: saidLimit, lost: false}
	cmd.Dir = dir

	cmd.Env = append(cmd.Environ(), relayedEnv+"=1")

	if c.env != nil {
		if set := c.env(dir); set != "" {
			cmd.Env = append(cmd.Environ(), set)
		}
	}

	cmd.Stdout = out
	cmd.Stderr = said
	cmd.WaitDelay = pipeWait
	noWindow(cmd)

	return process{cmd: cmd, out: out, said: said}
}

func answerOf(word string, run process, ran error) (json.RawMessage, error) {
	switch {
	case run.out.lost:
		return nil, fmt.Errorf("rtly %s: %w", word, errTooLong)
	case json.Valid(run.out.kept):
		return run.out.kept, nil
	default:
		if said := lastSaid(string(run.said.kept)); said != "" {
			return nil, &Error{Code: codeInternal, Message: said}
		}

		return nil, fmt.Errorf(
			"rtly %s: %w: %s",
			word,
			errors.Join(errNoReply, ran),
			strings.TrimSpace(string(run.said.kept)),
		)
	}
}

// lastSaid is what rtly itself said last, without the noise before it.
func lastSaid(said string) string {
	at := strings.LastIndex("\n"+said, "\nrtly: ")
	if at < 0 {
		return ""
	}

	message := strings.TrimSpace(strings.TrimPrefix(said[at:], "rtly: "))
	if strings.Contains(message, agent.OfflineEnv) {
		message += "\nIn the editor, turn off the setting rattlery.offline."
	}

	return message
}

// tail keeps the end of what is written, and takes all of it, so the child is never held up.
type tail struct {
	kept  []byte
	limit int
	lost  bool
}

func (t *tail) Write(data []byte) (int, error) {
	t.kept = append(t.kept, data...)
	if over := len(t.kept) - t.limit; over > 0 {
		t.kept = t.kept[over:]
		t.lost = true
	}

	return len(data), nil
}

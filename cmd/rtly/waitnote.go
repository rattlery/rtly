package main

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/say"
)

const waitNoteDelay = 2 * time.Second

func isConsole(stream any) bool {
	for {
		wrapped, ok := stream.(interface{ Unwrap() io.Writer })
		if _, reply := stream.(replyWriter); reply || !ok {
			break
		}

		stream = wrapped.Unwrap()
	}

	file, ok := stream.(*os.File)
	if !ok {
		return false
	}

	info, err := file.Stat()

	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// canAsk tells whether a person is there to answer a question.
func canAsk(deps env) bool {
	return mayAsk(deps, os.Getenv, atTerminal)
}

func mayAsk(deps env, getenv func(string) string, terminal func(any) bool) bool {
	return !underCI(getenv) && terminal(deps.stdin) && terminal(deps.stdout)
}

// atTerminal is isConsole without the null device, which is a character device too.
func atTerminal(stream any) bool {
	if file, ok := stream.(*os.File); ok {
		info, err := file.Stat()
		null, nullErr := os.Stat(os.DevNull)

		if err == nil && nullErr == nil && os.SameFile(info, null) {
			return false
		}
	}

	return isConsole(stream)
}

func watchHub(ctx context.Context, name string, stderr io.Writer) func() {
	if isQuiet(ctx) || !needsHub(name) || !isConsole(stderr) {
		return func() {}
	}

	return startWaitNote(unlessRetrying{stderr}, waitNoteDelay, hub.Host(hub.New().Base))
}

// unlessRetrying keeps the note off the line that says the hub is busy.
type unlessRetrying struct{ out io.Writer }

func (u unlessRetrying) Write(data []byte) (int, error) {
	if hub.Waiting() {
		return len(data), nil
	}

	return u.out.Write(data) //nolint:wrapcheck // passed through
}

func startWaitNote(out io.Writer, delay time.Duration, host string) func() {
	done := make(chan struct{})
	ended := make(chan struct{})

	go func() {
		defer close(ended)

		timer := time.NewTimer(delay)
		defer timer.Stop()

		select {
		case <-timer.C:
			say.Printf(out, "Contacting %s ...\n", host)
		case <-done:
		}
	}()

	return func() {
		close(done)
		<-ended
	}
}

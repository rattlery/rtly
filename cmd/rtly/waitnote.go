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

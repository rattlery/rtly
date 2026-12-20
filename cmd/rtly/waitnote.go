package main

import (
	"io"
	"os"
	"time"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/say"
)

const waitNoteDelay = 2 * time.Second

func isConsole(w io.Writer) bool {
	file, ok := w.(*os.File)
	if !ok {
		return false
	}

	info, err := file.Stat()

	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func watchHub(name string, stderr io.Writer) func() {
	if !needsHub(name) || !isConsole(stderr) {
		return func() {}
	}

	return startWaitNote(stderr, waitNoteDelay, hub.Host(hub.New().Base))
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
			say.Printf(out, "Waiting for the hub at %s ...\n", host)
		case <-done:
		}
	}()

	return func() {
		close(done)
		<-ended
	}
}

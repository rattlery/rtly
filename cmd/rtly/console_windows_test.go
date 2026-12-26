package main

import (
	"os"
	"testing"
)

func TestAConsoleIsATerminal(t *testing.T) {
	t.Parallel()

	console, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		t.Skip("no console here: " + err.Error())
	}

	t.Cleanup(func() { _ = console.Close() }) //nolint:errcheck // only opened

	if !atTerminal(console) {
		t.Error("a console is a terminal")
	}
}

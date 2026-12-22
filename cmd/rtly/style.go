package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"runtime"
	"slices"

	"github.com/rattlery/rtly/internal/progress"
)

const (
	flagQuiet      = "--quiet"
	flagQuietShort = "-q"
	red            = "\x1b[31m"
	yellow         = "\x1b[33m"
	plain          = "\x1b[0m"
)

type quietKey struct{}

func takeQuiet(args []string) ([]string, bool) {
	end := slices.Index(args, "--")
	if end < 0 {
		end = len(args)
	}

	head := slices.DeleteFunc(slices.Clone(args[:end]), func(arg string) bool {
		return arg == flagQuiet || arg == flagQuietShort
	})

	return append(head, args[end:]...), len(head) < end
}

func isQuiet(ctx context.Context) bool {
	quiet, _ := ctx.Value(quietKey{}).(bool)

	return quiet
}

// warnings keeps only warning lines, for --quiet.
type warnings struct{ out io.Writer }

func (w warnings) Write(data []byte) (int, error) {
	if !isWarning(data) {
		return len(data), nil
	}

	return w.out.Write(data) //nolint:wrapcheck // the writer passes errors through
}

func isWarning(data []byte) bool {
	return bytes.HasPrefix(data, []byte("Warning")) || bytes.HasPrefix(data, []byte("warning"))
}

// quietable commands print only what happened, so --quiet can drop it.
func quietable(name string) bool {
	switch name {
	case cmdAdd, cmdRemove, cmdUpdate, cmdFetch, cmdVendor, cmdVerify, cmdLock:
		return true
	}

	return false
}

type painter struct {
	out    io.Writer
	colour string
}

func (p painter) Write(data []byte) (int, error) {
	colour := p.colour
	if isWarning(data) {
		colour = yellow
	}

	if colour == "" {
		return p.out.Write(data) //nolint:wrapcheck // the writer passes errors through
	}

	body := bytes.TrimSuffix(data, []byte("\n"))
	painted := slices.Concat([]byte(colour), body, []byte(plain), data[len(body):])

	_, err := p.out.Write(painted)

	return len(data), err //nolint:wrapcheck // the writer passes errors through
}

// colourWanted follows NO_COLOR and leaves alone consoles that may not read ANSI codes.
func colourWanted(terminal bool, goos string, env func(string) string) bool {
	if !terminal || env("NO_COLOR") != "" || env("TERM") == "dumb" {
		return false
	}

	return goos != "windows" || env("WT_SESSION") != "" || env("TERM") != ""
}

func painted(out io.Writer, colour string) io.Writer {
	if !colourWanted(progress.Terminal(out), runtime.GOOS, os.Getenv) {
		return out
	}

	return painter{out: out, colour: colour}
}

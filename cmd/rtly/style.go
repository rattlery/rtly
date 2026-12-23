package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/progress"
)

const (
	flagQuiet      = "--quiet"
	flagQuietShort = "-q"
	bold           = "\x1b[1m"
	red            = "\x1b[1;31m"
	green          = "\x1b[1;32m"
	yellow         = "\x1b[1;33m"
	cyan           = "\x1b[36m"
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
	quiet, found := ctx.Value(quietKey{}).(bool)

	return found && quiet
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

var (
	lead    = regexp.MustCompile(`^(rtly:|[Ww]arning:|OK {2}|WARN {2}|FAIL {2}|Usage:)`)
	heading = regexp.MustCompile(`^[A-Z][A-Za-z ]{0,30}:$`)
	// The character before a name keeps the host inside a web address plain.
	namedPackage = regexp.MustCompile(
		`(^|[^/\w.])((?:github|gitlab)\.com/[\w.-]+/[\w-]+(?:\.[\w-]+)*)`,
	)
)

func paintLine(line string) string {
	if heading.MatchString(line) {
		return bold + line + plain
	}

	mark := lead.FindString(line)
	rest := namedPackage.ReplaceAllString(line[len(mark):], "${1}"+cyan+"${2}"+plain)

	if mark == "" {
		return rest
	}

	word := strings.TrimRight(mark, " ")
	colours := map[string]string{
		"rtly:": red, "FAIL": red, "Warning:": yellow, "warning:": yellow, "WARN": yellow,
		"OK": green, "Usage:": bold,
	}

	return colours[word] + word + plain + mark[len(word):] + rest
}

type painter struct{ out io.Writer }

// Unwrap lets say.Raw keep machine output free of colour.
func (p painter) Unwrap() io.Writer { return p.out }

func (p painter) Write(data []byte) (int, error) {
	lines := strings.Split(string(data), "\n")
	for i := range lines {
		lines[i] = paintLine(lines[i])
	}

	_, err := io.WriteString(p.out, strings.Join(lines, "\n"))

	return len(data), err
}

// colourWanted follows NO_COLOR, and asks console where the terminal does not say it reads colour.
func colourWanted(goos string, env func(string) string, console func() bool) bool {
	if env("NO_COLOR") != "" || env("TERM") == "dumb" {
		return false
	}

	return goos != "windows" || env("WT_SESSION") != "" || env("TERM") != "" || console()
}

// painted colours what goes to a terminal, and nothing for a command run with --json.
func painted(args []string, out io.Writer) io.Writer {
	file, ok := out.(*os.File)
	if !ok || !progress.Terminal(out) || slices.Contains(args, flagJSON) {
		return out
	}

	if !colourWanted(runtime.GOOS, os.Getenv, func() bool { return ansiConsole(file) }) {
		return out
	}

	return painter{out: out}
}

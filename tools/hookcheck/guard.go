package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

const (
	hashLen  = 7
	kindPath = "local path"
	kindTerm = "private term"
)

var errNoTerms = errors.New("rattlery.privateterms is unset, or its file is missing or empty")

type finding struct {
	where string
	kind  string
}

type scanner struct {
	drive *regexp.Regexp
	share *regexp.Regexp
	hunk  *regexp.Regexp
	terms []string
}

func newScanner(terms []string) scanner {
	return scanner{
		drive: regexp.MustCompile(`(^|[^A-Za-z0-9])[A-Za-z]:[\\/]`),
		share: regexp.MustCompile(`(^|[^\\])\\\\[A-Za-z0-9_.-]+\\[A-Za-z0-9_$.-]`),
		hunk:  regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`),
		terms: terms,
	}
}

func (s scanner) kinds(text string) []string {
	var kinds []string

	if s.drive.MatchString(text) || s.share.MatchString(text) {
		kinds = append(kinds, kindPath)
	}

	lower := strings.ToLower(text)
	for _, term := range s.terms {
		if strings.Contains(lower, term) {
			kinds = append(kinds, kindTerm)

			break
		}
	}

	return kinds
}

func parseTerms(data string) []string {
	var terms []string

	for line := range strings.SplitSeq(data, "\n") {
		line = strings.ToLower(strings.TrimSpace(line))
		if line != "" && !strings.HasPrefix(line, "#") {
			terms = append(terms, line)
		}
	}

	return terms
}

func git(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // fixed git arguments

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}

	return out, nil
}

func loadScanner(ctx context.Context) (scanner, error) {
	out, err := git(ctx, "config", "--get", "rattlery.privateterms")
	if err != nil {
		return scanner{}, errNoTerms
	}

	data, err := os.ReadFile(strings.TrimSpace(string(out)))
	if err != nil {
		return scanner{}, errNoTerms
	}

	terms := parseTerms(string(data))
	if len(terms) < 1 {
		return scanner{}, errNoTerms
	}

	return newScanner(terms), nil
}

type diffState struct {
	found     []finding
	file      string
	commit    string
	scan      scanner
	line      int
	remaining int
}

func (d *diffState) report(where, text string) {
	for _, kind := range d.scan.kinds(text) {
		d.found = append(d.found, finding{where: d.commit + where, kind: kind})
	}
}

func atoi(text string) int {
	n, err := strconv.Atoi(text)
	if err != nil {
		return 0
	}

	return n
}

func (d *diffState) header(text string) {
	match := d.scan.hunk.FindStringSubmatch(text)
	if match == nil {
		return
	}

	d.line = atoi(match[1])

	d.remaining = 1
	if match[2] != "" {
		d.remaining = atoi(match[2])
	}
}

func (d *diffState) handle(text string) {
	switch {
	case d.remaining > 0 && strings.HasPrefix(text, "+"):
		d.report(d.file+":"+strconv.Itoa(d.line), text[1:])

		d.line++
		d.remaining--
	case strings.HasPrefix(text, "\x01"):
		d.commit = text[1:min(1+hashLen, len(text))] + " "
	case strings.HasPrefix(text, "diff --git "):
		d.remaining = 0
		_, d.file, _ = strings.Cut(text, " b/")
		d.report(d.file+" (file name)", d.file)
	case strings.HasPrefix(text, "@@"):
		d.header(text)
	default:
	}
}

func scanDiff(r io.Reader, s scanner) ([]finding, error) {
	state := diffState{scan: s, found: nil, file: "", commit: "", line: 0, remaining: 0}
	reader := bufio.NewReader(r)

	for {
		text, err := reader.ReadString('\n')
		state.handle(strings.TrimRight(text, "\r\n"))

		if errors.Is(err, io.EOF) {
			return state.found, nil
		}

		if err != nil {
			return nil, fmt.Errorf("read diff: %w", err)
		}
	}
}

func scanMessages(out []byte, scan scanner) []finding {
	var found []finding

	for record := range strings.SplitSeq(string(out), "\x1e") {
		hash, body, ok := strings.Cut(strings.TrimSpace(record), "\x1f")
		if !ok {
			continue
		}

		for _, kind := range scan.kinds(body) {
			found = append(
				found,
				finding{where: hash[:min(hashLen, len(hash))] + " commit message", kind: kind},
			)
		}
	}

	return found
}

func collectStaged(ctx context.Context, scan scanner) ([]finding, error) {
	out, err := git(ctx, "-c", "core.quotepath=false", "diff", "--cached", "--no-ext-diff",
		"--no-renames", "-U0")
	if err != nil {
		return nil, err
	}

	return scanDiff(bytes.NewReader(out), scan)
}

func collectHistory(ctx context.Context, scan scanner) ([]finding, error) {
	out, err := git(ctx, "-c", "core.quotepath=false", "log", "--all", "--no-ext-diff",
		"--no-renames", "-p", "-U0", "--format=%x01%H")
	if err != nil {
		return nil, err
	}

	found, err := scanDiff(bytes.NewReader(out), scan)
	if err != nil {
		return nil, err
	}

	messages, err := git(ctx, "log", "--all", "--format=%H%x1f%B%x1e")
	if err != nil {
		return nil, err
	}

	return append(found, scanMessages(messages, scan)...), nil
}

func runGuard(ctx context.Context, args []string, out *log.Logger) int {
	allHistory := len(args) == 1 && args[0] == "--all-history"
	if len(args) > 0 && !allHistory {
		return usage(out)
	}

	scan, err := loadScanner(ctx)
	if err != nil {
		out.Println("guard:", err)
		out.Println("run: make hooks TERMS=<path to the private terms file>")

		return exitUsage
	}

	collect := collectStaged
	if allHistory {
		collect = collectHistory
	}

	found, err := collect(ctx, scan)
	if err != nil {
		out.Println("guard:", err)

		return exitUsage
	}

	for _, f := range found {
		out.Printf("guard: %s: %s", f.where, f.kind)
	}

	if len(found) > 0 {
		return exitFindings
	}

	return exitOK
}

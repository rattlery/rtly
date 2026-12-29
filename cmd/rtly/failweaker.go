package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/calls"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
	judging "github.com/rattlery/rtly/internal/judge"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

const (
	flagFailOnWeaker = "--fail-on-weaker"
	failedOnKey      = "failed_on"
	weakerKey        = "weaker"
)

// weakerError is the gate a project switched on, which has its own exit code.
type weakerError struct{ error }

func (e weakerError) Unwrap() error { return e.error }

func gateFailed(format string, args ...any) error {
	return weakerError{fmt.Errorf(format, args...)} //nolint:err113 // words for the reader
}

// gate is what switched the failure on, empty when nothing did, and what moved to a weaker contract.
type gate struct {
	by   string
	rows []weakerRow
}

type gateKey struct{}

type weakerRow struct {
	Package  string `json:"package"`
	From     string `json:"from"`
	To       string `json:"to"`
	Function string `json:"function"`
	Change   string `json:"change"`
}

// gateFlag is the flag as it was typed, empty when it was not.
type gateFlag string

// takeGateFlag returns args without the flag, and the flag when it was there.
func takeGateFlag(args []string) ([]string, gateFlag) {
	isFlag := func(arg string) bool { return arg == flagFailOnWeaker }

	rest := slices.DeleteFunc(slices.Clone(args), isFlag)
	if len(rest) == len(args) {
		return rest, ""
	}

	return rest, flagFailOnWeaker
}

// gateIn names what switched the gate on for the project in dir.
func gateIn(dir string, flagged gateFlag) (string, error) {
	if flagged != "" {
		return string(flagged), nil
	}

	cfg, err := config.Load(dir)
	if err != nil {
		// A file that asks for the gate and cannot be read must not pass.
		file := filepath.Join(dir, config.FileName)

		text, readErr := os.ReadFile(file) //nolint:gosec // the project's file
		if readErr == nil && strings.Contains(string(text), config.KeyFailOnWeaker) {
			return "", usageError(err.Error())
		}

		return "", nil
	}

	if cfg.FailOnWeaker {
		return config.KeyFailOnWeaker + " in " + config.FileName, nil
	}

	return "", nil
}

// compareResult is what comparing the claims of two versions gave.
type compareResult struct {
	changes  []diff.Change
	compared bool
}

func (g *gate) moved(name, from, after string, got compareResult) {
	if !got.compared && got.changes == nil {
		g.rows = append(g.rows, weakerRow{
			Package: name, From: from, To: after, Function: "",
			Change: "the claims could not be compared",
		})

		return
	}

	for _, change := range got.changes {
		if !change.Weaker {
			continue
		}

		line, _, _ := strings.Cut(change.Text, "\n")
		g.rows = append(g.rows, weakerRow{
			Package: name, From: from, To: after, Function: change.Covers, Change: line,
		})
	}
}

func gateMoved(ctx context.Context, name, from, to string, got compareResult) {
	if held, on := ctx.Value(gateKey{}).(*gate); on {
		held.moved(name, from, to, got)
	}
}

func (g *gate) say(deps env) {
	for _, row := range g.rows {
		where := ""
		if row.Package != "" {
			where = fmt.Sprintf("%s %s to %s: ", row.Package, row.From, row.To)
		}

		if row.Function != "" {
			where += "in " + row.Function + ": "
		}

		say.Printf(deps.stdout, "Weaker: %s%s\n", where, row.Change)
	}

	deps.put(failedOnKey, g.rows)
}

func (g *gate) failure(next string) error {
	noun := "contracts or proofs got weaker"
	if len(g.rows) == 1 {
		noun = "contract or proof got weaker"
	}

	return gateFailed("%d %s, and %s is on. %s", len(g.rows), noun, g.by, next)
}

func updateGate(deps env, held *gate, mode updateMode) error {
	if len(held.rows) == 0 {
		return nil
	}

	held.say(deps)

	row := held.rows[0]
	read := fmt.Sprintf("Read it with rtly diff %s %s %s.", row.Package, row.From, row.To)

	if mode&previewUpdate != 0 {
		return held.failure("Nothing was changed. " + read +
			" To take it, run rtly update without the gate.")
	}

	return held.failure("rtly.lock already has the new versions. " + read +
		" To accept, commit them. To go back, restore rtly.toml, rtly.lock and MODULE.bazel with git, " +
		"run rtly fetch and keep the old version with a range such as " +
		strconv.Quote(row.Package+"@="+row.From) + " in rtly.toml.")
}

func diffGate(deps env, gateBy, name, before, after string, changes []diff.Change) error {
	if gateBy == "" || diff.Weaker(changes) == 0 {
		return nil
	}

	held := &gate{by: gateBy, rows: nil}
	held.moved(name, before, after, compareResult{changes: changes, compared: true})
	held.say(deps)

	stay := "stay on the old version"
	if name != "" {
		stay = "stay on " + before
	}

	off := "run again without " + flagFailOnWeaker
	if gateBy != flagFailOnWeaker {
		off = "set " + config.KeyFailOnWeaker + " = false in " + config.FileName
	}

	return held.failure("Read the lines marked !. Then " + stay + ", or to accept it " + off + ".")
}

// callsGate fails on each call of a locked function that no proved contract covers.
func callsGate(deps env, gateBy string, found *calls.Found, listing error) error {
	if listing != nil {
		return gateFailed(
			"%s is on and the calls could not be listed, so none is known to be proved: %w",
			gateBy,
			listing,
		)
	}

	lines, err := uninstalledLines()
	if err != nil {
		return err
	}

	lines = append(lines, unprovedLines(found)...)
	if len(lines) == 0 {
		return nil
	}

	for _, line := range lines {
		say.Printf(deps.stdout, "Unproved: %s\n", line)
	}

	deps.put(failedOnKey, lines)

	off := "run without " + flagFailOnWeaker
	if gateBy != flagFailOnWeaker {
		off = "set " + config.KeyFailOnWeaker + " = false in " + config.FileName
	}

	return gateFailed("%d of the lines above have no proof, and %s is on. "+
		"Take a version that proves them or stop calling them, or %s.", len(lines), gateBy, off)
}

func uninstalledLines() ([]string, error) {
	file, err := lock.Read(".")
	if err != nil {
		return nil, fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	var lines []string

	for _, row := range file.Packages {
		_, err = os.Stat(path.Join(".rtly", "pkgs", row.Name, row.Version))
		if errors.Is(err, os.ErrNotExist) {
			lines = append(lines, fmt.Sprintf(
				"%s@%s is not installed, so its calls cannot be judged: run rtly fetch",
				row.Name,
				row.Version,
			))
		}
	}

	return lines, nil
}

func unprovedLines(found *calls.Found) []string {
	var lines []string

	for idx := range found.Used {
		used := &found.Used[idx]
		for _, item := range used.Functions {
			if item.Contract == calls.Proved {
				continue
			}

			contract := cmp.Or(judging.ContractWord(used, &item), calls.Unread)
			lines = append(lines, fmt.Sprintf("%s (%s@%s): %s, first at %s",
				item.Name, used.Name, used.Version, contract, item.First))
		}
	}

	return lines
}

// gatedJSON prints plain, or adds the fields to the failure so that the reply stays one object.
func gatedJSON(deps env, failed error, plain any, fields map[string]any) error {
	if failed == nil {
		return printJSON(deps.stdout, plain)
	}

	for key, value := range fields {
		deps.put(key, value)
	}

	return failed
}

func gateHere(flagged gateFlag) (string, error) {
	here, err := os.Getwd()
	if err != nil {
		return gateIn(".", flagged)
	}

	return gateIn(bazel.ProjectDir(here), flagged)
}

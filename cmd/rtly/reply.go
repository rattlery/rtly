package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/doctor"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	flagPublish = "--publish"
	keyError    = "error"
	warningsKey = "warnings"
)

func errorCode(exit int) string {
	for _, kind := range exitKinds() {
		if kind.code == exit && kind.name != "" {
			return kind.name
		}
	}

	return "refused"
}

func putError(reply map[string]any, message string, exit int) {
	if reply != nil {
		reply[keyError] = map[string]any{"code": errorCode(exit), "message": message, "exit": exit}
	}
}

func putFailure(reply map[string]any, err error, exit int) {
	var fixed fixedError
	if !errors.As(err, &fixed) {
		putError(reply, err.Error(), exit)

		return
	}

	putError(reply, fixed.error.Error(), exit)

	if failure, ok := reply[keyError].(map[string]any); ok {
		failure["fix"] = fixed.fix
	}
}

type replyWriter struct {
	io.Writer

	reply map[string]any
}

func replyInto(out io.Writer, reply map[string]any) io.Writer {
	if reply == nil {
		return out
	}

	return replyWriter{Writer: out, reply: reply}
}

func (w replyWriter) Unwrap() io.Writer { return w.Writer }

func (e env) put(key string, value any) {
	if out, ok := e.stdout.(replyWriter); ok {
		out.reply[key] = value
	}
}

// withWarnings puts the warnings said beside a JSON reply into it, for a caller that reads only that.
func withWarnings(out []byte, said string) string {
	var (
		doc      map[string]json.RawMessage
		warnings []string
	)

	if json.Unmarshal(out, &doc) != nil {
		return string(out)
	}

	_ = json.Unmarshal(doc[warningsKey], &warnings) //nolint:errcheck // absent in most replies

	before := len(warnings)

	for line := range strings.Lines(said) {
		head, rest, _ := strings.Cut(strings.TrimSpace(line), ": ")
		rest = strings.TrimSuffix(rest, ".")

		if strings.EqualFold(head, "warning") &&
			!slices.ContainsFunc(warnings, func(old string) bool {
				return strings.TrimSuffix(old, ".") == rest
			}) {
			warnings = append(warnings, rest)
		}
	}

	if len(warnings) == before {
		return string(out)
	}

	raw, err := plainJSON(warnings, "")
	if err == nil {
		doc[warningsKey] = raw
		raw, err = plainJSON(doc, "")
	}

	if err != nil {
		return string(out)
	}

	return string(raw)
}

// heard passes stderr on and keeps a copy for the warnings of a JSON reply.
type heard struct {
	under io.Writer
	said  *strings.Builder
}

func (h heard) Unwrap() io.Writer { return h.under }

func (h heard) Write(data []byte) (int, error) {
	_, _ = h.said.Write(data)

	return h.under.Write(data) //nolint:wrapcheck // the stream's own error
}

// warned runs a command, and puts the warnings of one that answers in JSON into that answer.
func warned(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || !wantsReply(args) && !failsInJSON(args) {
		return dispatch(ctx, args, stdin, stdout, stderr)
	}

	var (
		out  bytes.Buffer
		said strings.Builder
	)

	code := dispatch(ctx, args, stdin, &out, heard{under: stderr, said: &said})

	text := out.String()
	if code == exitOK || wantsReply(args) {
		text = laidOut(out.Bytes(), said.String())
	}

	_, err := io.WriteString(stdout, text)
	if err != nil {
		return exitRefused
	}

	return code
}

// laidOut is the answer with the warnings in it, laid out as the others are.
func laidOut(out []byte, said string) string {
	text := withWarnings(out, said)

	var laid bytes.Buffer
	if text != string(out) && json.Indent(&laid, []byte(text), "", "  ") == nil {
		text = string(say.JSON(laid.Bytes())) + "\n"
	}

	return text
}

func wantsReply(args []string) bool {
	switch args[0] {
	case cmdAdd, cmdVerify, cmdAudit, cmdPublish, cmdList, cmdLock,
		cmdUpdate, cmdRemove, cmdTidy, cmdFetch, cmdCache, cmdLicenses, cmdBump, cmdOverride, cmdRecheck, cmdMCP,
		cmdNew, cmdInit, cmdVendor, cmdLogout:
		return slices.Contains(args, flagJSON)
	case cmdToolchain:
		return len(args) > 1 && args[1] == wordPin && slices.Contains(args, flagJSON)
	}

	return false
}

func failsInJSON(args []string) bool {
	switch args[0] {
	case cmdInfo,
		cmdDocs,
		cmdSearch,
		cmdOutdated,
		cmdDiff,
		cmdWhy,
		cmdTree,
		cmdClaims,
		cmdSBOM,
		cmdToolchain,
		cmdDoctor:
		return slices.Contains(args, flagJSON)
	}

	return false
}

func addsFailure(args []string) bool { return failsInJSON(args) || runsInJSON(args) }

// runsInJSON tells a check or test asked for JSON, where a word after -- belongs to Bazel.
func runsInJSON(args []string) bool {
	return (args[0] == cmdCheck || args[0] == cmdTest) && slices.Contains(ownArgs(args), flagJSON)
}

type spoken struct {
	io.Writer

	written bool
}

func (t *spoken) Write(data []byte) (int, error) {
	t.written = true

	return t.Writer.Write(data) //nolint:wrapcheck // the stream's own error
}

// These commands print their own JSON, so only a failure is added here.
func failedInJSON(
	ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer,
) int {
	reply := map[string]any{}
	answered := &spoken{Writer: stdout, written: false}
	code := perform(ctx, args, stdin, answered, stderr, reply)

	if _, failed := reply[keyError]; !failed || answered.written {
		return code
	}

	err := printJSON(stdout, reply)
	if err != nil {
		return exitRefused
	}

	return code
}

func replied(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	rest, _ := takeJSON(args)
	reply := map[string]any{}
	code := perform(ctx, rest, stdin, stderr, stderr, reply)

	err := printJSON(stdout, reply)
	if err != nil {
		return exitRefused
	}

	return code
}

// list makes key an empty list where nothing is there yet.
func (e env) list(key string) {
	if out, ok := e.stdout.(replyWriter); ok {
		if _, found := out.reply[key]; !found {
			out.reply[key] = []any{}
		}
	}
}

func (e env) add(key string, row any) {
	if out, ok := e.stdout.(replyWriter); ok {
		rows, found := out.reply[key].([]any)
		if !found {
			rows = []any{}
		}

		out.reply[key] = append(rows, row)
	}
}

func (e env) replying() bool {
	_, ok := e.stdout.(replyWriter)

	return ok
}

const (
	keyName      = "name"
	trustTierKey = "trust_tier"
	codeProblems = "problems_found"
	codeNotFound = "not_found"
)

func putProblemsCode(reply map[string]any, err error) {
	var found problemsError

	failure, ok := reply[keyError].(map[string]any)

	switch {
	case !ok:
	case errors.As(err, &found):
		failure["code"] = codeProblems
	case fetch.NoSuchPackage(err):
		failure["code"] = codeNotFound
	default:
	}
}

func doctorChecks(lines []string) []map[string]string {
	checks := make([]map[string]string, 0, len(lines))

	for _, line := range lines {
		status, rest, _ := strings.Cut(line, " ")
		name, text, _ := strings.Cut(strings.TrimSpace(rest), " ")
		check := map[string]string{
			keyName: name, statusKey: strings.ToLower(status),
			"text": strings.TrimSpace(text),
		}
		checks = append(checks, check)

		// The line starts "AI agents", so the check was named AI, which a consumer may still read.
		if name == "AI" {
			renamed := maps.Clone(check)
			renamed[keyName], renamed["text"] = "agents", strings.TrimPrefix(
				check["text"],
				"agents ",
			)
			checks = append(checks, renamed)
		}
	}

	return checks
}

func addedJSON(all []fetch.Result) []map[string]any {
	out := make([]map[string]any, 0, len(all))

	for i := range all {
		out = append(out, map[string]any{
			keyName: all[i].Name, cmdVersion: all[i].Version, "tier": all[i].Tier,
			trustTierKey: all[i].TrustTier,
			"sha256":     all[i].SHA256, "imported": all[i].Imported,
		})
	}

	return out
}

func doctorArgs(args []string) bool {
	return !slices.ContainsFunc(args, func(arg string) bool {
		return arg != flagJSON && arg != flagPublish
	})
}

func sayUnstated(report io.Writer, args []string) {
	_, err := os.Stat(pack.ManifestFile)
	if slices.Contains(args, flagPublish) && errors.Is(err, fs.ErrNotExist) {
		say.Printf(report, "WARN  project   no %s here: run rtly init first\n", pack.ManifestFile)
	}
}

func sayToolchainState(report io.Writer) {
	notes := overrideNotes(".")
	for _, note := range notes {
		say.Printf(report, "WARN  note      %s\n", note)
	}

	if len(notes) == 0 {
		sayNoToolchain(report)
	}
}

func sayNoToolchain(report io.Writer) {
	if agent.LocalCompiler() {
		if doctor.CanPublish() && claims.OwnRattle() == "" {
			say.Printf(
				report,
				"INFO  toolchain none of your own, and builds need it: %s\n",
				claims.SetOwn,
			)
		}

		return
	}

	root, err := toolchain.DefaultRoot()
	if err != nil || !doctor.CanPublish() || workspaceFor(root, pinnedHere(root)) != "" {
		return
	}

	say.Printf(report, "INFO  toolchain none installed, and builds need it: %s\n", installToolchain)
}

func sayOldTagCheck(report io.Writer, args []string) {
	if !slices.Contains(args, flagPublish) {
		return
	}

	for _, note := range initman.OldTagCheck(".") {
		say.Printf(report, "WARN  note      %s\n", note)
	}
}

func sayDevOnly(report io.Writer, args []string) {
	if !slices.Contains(args, flagPublish) {
		return
	}

	for _, warning := range devOnlyWarnings(".") {
		say.Printf(report, "WARN  project   %s\n", warning)
	}
}

// publisher tells that what only publishing needs is a warning here.
func publisher(args []string) bool {
	_, err := os.Stat(pack.ManifestFile)

	return err == nil || slices.Contains(args, flagPublish)
}

func doctorCmd(ctx context.Context, args []string, stdout io.Writer) int {
	var report strings.Builder

	sayUnstated(&report, args)

	base := hub.New().Base
	hosts := fetch.HostsFor(base)
	code := doctor.Run(ctx, &report, buildVersion(), doctor.Hosts{
		Hub: base, Files: hosts.Files, Mirror: hosts.Mirror,
	})
	sayToolchainState(&report)
	sayStd(ctx, &report)

	sayOldTagCheck(&report, args)
	sayDevOnly(&report, args)

	blocked := doctor.PublishBlocker()
	_, ready := doctor.Needs()
	message := "doctor found a problem: see its lines"

	if slices.Contains(args, flagPublish) && blocked != "" && code == exitOK {
		code, message = exitUnsupported, blocked
	}

	said := report.String()
	if publisher(args) {
		said = strings.ReplaceAll(said, "\nINFO  ", "\nWARN  ")
	}

	said += agentsWithout()

	if !slices.Contains(args, flagJSON) {
		say.Printf(stdout, "%s", said)

		return code
	}

	lines := strings.Split(strings.TrimRight(said, "\n"), "\n")
	reply := map[string]any{
		"can_publish": blocked == "" && ready,
		"lines":       lines,
		"checks":      doctorChecks(lines),
	}

	if code != exitOK {
		putError(reply, message, code)
	}

	err := printJSON(stdout, reply)
	if err != nil {
		return exitRefused
	}

	return code
}

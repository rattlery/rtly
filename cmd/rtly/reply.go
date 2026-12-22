package main

import (
	"context"
	"io"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/doctor"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/say"
)

const (
	flagPublish = "--publish"
	keyError    = "error"
)

func errorCode(exit int) string {
	switch exit {
	case exitUsage:
		return "usage"
	case exitVerify:
		return "verify_failed"
	case exitNetwork:
		return "network"
	case exitUnsupported:
		return "unsupported"
	case exitMissing:
		return "not_installed"
	case exitCannotRun:
		return "cannot_run"
	}

	return "refused"
}

func putError(reply map[string]any, message string, exit int) {
	if reply != nil {
		reply[keyError] = map[string]any{"code": errorCode(exit), "message": message, "exit": exit}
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

func (e env) put(key string, value any) {
	if out, ok := e.stdout.(replyWriter); ok {
		out.reply[key] = value
	}
}

func wantsReply(args []string) bool {
	switch args[0] {
	case cmdAdd, cmdVerify, cmdAudit, cmdPublish, cmdList, cmdLock,
		cmdUpdate, cmdRemove, cmdFetch, cmdCache, cmdLicenses:
		return slices.Contains(args, flagJSON)
	}

	return false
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

const keyName = "name"

func addedJSON(all []fetch.Result) []map[string]any {
	out := make([]map[string]any, 0, len(all))

	for i := range all {
		out = append(out, map[string]any{
			keyName: all[i].Name, cmdVersion: all[i].Version, "tier": all[i].Tier,
			"sha256": all[i].SHA256, "imported": all[i].Imported,
		})
	}

	return out
}

func doctorArgs(args []string) bool {
	return !slices.ContainsFunc(args, func(arg string) bool {
		return arg != flagJSON && arg != flagPublish
	})
}

func doctorCmd(ctx context.Context, args []string, stdout io.Writer) int {
	var report strings.Builder

	code := doctor.Run(ctx, &report, buildVersion(), hub.New().Base, fetch.FilesURL())
	blocked := doctor.PublishBlocker()
	message := "doctor found a problem: see its lines"

	if slices.Contains(args, flagPublish) && blocked != "" && code == exitOK {
		code, message = exitUnsupported, blocked
	}

	if !slices.Contains(args, flagJSON) {
		say.Printf(stdout, "%s", report.String())

		return code
	}

	reply := map[string]any{
		"can_publish": blocked == "",
		"lines":       strings.Split(strings.TrimRight(report.String(), "\n"), "\n"),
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

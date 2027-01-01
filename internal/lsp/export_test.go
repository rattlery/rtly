package lsp

import (
	"context"
	"os/exec"
	"time"

	"github.com/rattlery/rtly/internal/judge"
)

// ForHover is the .rt hover of a call with these texts from outside.
func ForHover(declaration, function, said string) string {
	found := new(called)
	found.item.Declaration = declaration
	found.use.Function, found.use.Package, found.use.Version = function, said, said

	answer := new(judge.Answer)
	answer.Word, answer.Reason = judge.NotKnown, said
	answer.Doubts, answer.AsOf = []string{said}, said
	answer.Marks.Disputed, answer.Why.Dependency, answer.Why.Kind = said, said, judge.NotLocked
	answer.Other.May, answer.Other.Unpinned = true, said

	return hoverText(found, answer)
}

func ForMarkdown(text string) string { return markdown(text) }

func ForClean(text string) string { return clean(text) }

func ForPlain(text string) string { return plain(text) }

func ForWire(body []byte) []byte { return visible(body) }

// SetLeaving shortens how long a write may go on after the editor left.
func SetLeaving(server *Server, limit, grace time.Duration) {
	server.leaveAfter, server.Child.grace = limit, grace
}

// UseAntt starts command in the place of antt.
func UseAntt(server *Server, command func(context.Context, ...string) (*exec.Cmd, error)) {
	server.antt.command = command
}

// UseFormatter puts run in the place of the formatter of .rt files.
func UseFormatter(server *Server, run func(context.Context, string) (string, error)) {
	server.format.find = func(string) (formatText, bool) { return run, true }
}

// KillAntt ends the antt that runs.
func KillAntt(server *Server) {
	server.antt.mu.Lock()
	client := server.antt.client
	server.antt.mu.Unlock()

	client.Kill()
	<-client.Done()
}

// ProofState is the word the contract hints and views show of a package call.
func (s *Server) ProofState(ctx context.Context, uri string, position Position) string {
	return s.proofState(ctx, uri, position)
}

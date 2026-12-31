package lsp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime/debug"
	"time"

	"github.com/rattlery/rtly/internal/ide"
)

const logError = 1

var errPanic = errors.New("internal error")

// log writes a line to the editor's log.
func (s *Server) log(level int, message string) {
	s.Notify(logMethod, map[string]any{"type": level, "message": message})
}

// rescue, deferred, keeps the server up when one piece of work panics.
//
//nolint:gocritic // ptrToRefParam: it sets the caller's error
func (s *Server) rescue(failed *error) {
	got := recover() //nolint:revive // every caller defers rescue itself
	if got == nil {
		return
	}

	s.log(logError, fmt.Sprintf("rtly: %v: %v\n%s", errPanic, got, debug.Stack()))

	if failed != nil {
		*failed = fmt.Errorf("%w: %v", errPanic, got)
	}
}

// paused runs run once no later edit has come under key for typingPause.
func (s *Server) paused(key string, run func(context.Context)) {
	s.mu.Lock()
	s.edits[key]++
	turn := s.edits[key]
	s.mu.Unlock()

	s.background(func(ctx context.Context) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(typingPause):
		}

		s.mu.Lock()

		last := s.edits[key] == turn
		if last {
			delete(s.edits, key)
		}
		s.mu.Unlock()

		if last {
			run(ctx)
		}
	})
}

// forget drops the readings of the projects in a folder that the editor closed.
func (s *Server) forget(method, folder string) {
	if method != methodFolders {
		return
	}

	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()

	maps.DeleteFunc(s.shared.projects, func(dir string, _ *ide.Project) bool {
		return inFolder(folder, dir)
	})
}

func inFolder(folder, dir string) bool {
	_, inside := within(folder, dir)

	return inside
}

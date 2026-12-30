package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

const (
	cmdEditor = "editor"
	wordSetup = "setup"
	// The word, and one stray that is named back.
	editorArgs = 2
)

var errLater = errors.New("is not built yet")

func editorDoc() doc {
	return doc{
		name:     cmdEditor,
		args:     wordSetup,
		need:     "the word " + wordSetup,
		summary:  "set up your editor for Rattle (not built yet)",
		examples: []string{"rtly editor setup"},
		exits:    []int{0, 1, 2},
		notes:    "It is not built yet. Any editor that speaks the Language Server Protocol can start rtly lsp.",
		hub:      false,
	}
}

func editorCmd(_ context.Context, _ env, args []string) error {
	if args[0] != wordSetup {
		return strayArgs(cmdEditor, args)
	}

	if len(args) > 1 {
		return strayArgs(cmdEditor, args[1:])
	}

	return fmt.Errorf("rtly %s %s %w", cmdEditor, wordSetup, errLater)
}

// jsonUnbuilt refuses --json of a command that has no JSON answer yet.
func jsonUnbuilt(
	name string, run func(context.Context, env, []string) error,
) func(context.Context, env, []string) error {
	return func(ctx context.Context, deps env, args []string) error {
		if slices.Contains(ownArgs(args), flagJSON) {
			return fmt.Errorf("rtly %s %s %w", name, flagJSON, errLater)
		}

		return run(ctx, deps, args)
	}
}

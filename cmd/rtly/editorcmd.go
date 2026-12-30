package main

import (
	"context"
	"errors"
	"fmt"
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

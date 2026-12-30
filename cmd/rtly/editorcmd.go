package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/editorsetup"
	"github.com/rattlery/rtly/internal/say"
)

const (
	cmdEditor = "editor"
	wordSetup = "setup"
	// The word, an editor, --dry-run and --yes.
	editorArgs = 4
)

func editorDoc() doc {
	return doc{
		name:     cmdEditor,
		args:     wordSetup + " <editor> [" + flagDryRun + "] [" + flagYes + "]",
		need:     "the word " + wordSetup + " and an editor",
		summary:  "set up your editor for Rattle",
		examples: []string{"rtly editor setup helix", "rtly editor setup zed --dry-run"},
		exits:    []int{0, 1, 2},
		notes: "Writes the settings that make your editor start rtly lsp, after showing them and asking. " +
			flagDryRun + " only shows them, " + flagYes + " writes without asking. Other settings " +
			"are kept, and a file that cannot be read safely is left alone. The editors are " +
			strings.Join(
				editorsetup.Names(),
				", ",
			) + ".",
		hub: false,
	}
}

func editorCmd(_ context.Context, deps env, args []string) error {
	if args[0] != wordSetup {
		return strayArgs(cmdEditor, args)
	}

	asked := editorWords(args[1:])
	names := asked.names

	if len(names) != 1 || !slices.Contains(editorsetup.Names(), names[0]) {
		return usageError(cmdEditor + " " + wordSetup + " takes one of " +
			strings.Join(editorsetup.Names(), ", ") + ". " + usageOf(cmdEditor))
	}

	home, err := thisHome()
	if err != nil {
		return err
	}

	prepare := func() (editorsetup.Setup, error) {
		return editorsetup.Prepare(names[0], &editorsetup.Machine{
			Getenv: home.Getenv, Dir: home.Dir, Config: home.Config, GOOS: home.GOOS,
		})
	}

	setup, err := prepare()
	if err != nil {
		return fmt.Errorf("set up %s: %w", names[0], err)
	}

	if len(setup.Files) == 0 {
		sayDone(deps, names[0], &setup, "is already set up", "has the setting already")

		return nil
	}

	return writeSetup(deps, names[0], &setup, asked, prepare)
}

type setupWords struct {
	names    []string
	dry, yes bool
}

func editorWords(args []string) setupWords {
	out := setupWords{names: nil, dry: false, yes: false}

	for _, word := range args {
		switch word {
		case flagDryRun:
			out.dry = true
		case flagYes:
			out.yes = true
		default:
			out.names = append(out.names, word)
		}
	}

	return out
}

func writeSetup(
	deps env, name string, setup *editorsetup.Setup, asked setupWords,
	prepare func() (editorsetup.Setup, error),
) error {
	for index := range setup.Files {
		say.Printf(
			deps.stdout,
			"%s gets:\n\n%s\n",
			setup.Files[index].Path,
			setup.Files[index].Adds,
		)
	}

	switch {
	case asked.dry:
		say.Printf(deps.stdout, "Nothing was written.\n")

		return nil
	case asked.yes:
	case !mayPrompt(deps):
		say.Printf(deps.stdout, "Nothing was written. Add %s to write it.\n", flagYes)

		return nil
	default:
		say.Printf(deps.stdout, "Write it? [y/N] ")

		if !saidYes(readLine(deps.stdin)) {
			say.Printf(deps.stdout, "Nothing was written.\n")

			return nil
		}
	}

	// Read again, so that what was saved while the question waited is kept.
	now, err := prepare()

	errs := []error{err}
	for index := range now.Files {
		errs = append(errs, editorsetup.Write(&now.Files[index]))
	}

	err = errors.Join(errs...)
	if err != nil {
		return fmt.Errorf("set up %s: %w", name, err)
	}

	sayDone(deps, name, setup, "is set up", "has the setting now")

	return nil
}

func sayDone(deps env, name string, setup *editorsetup.Setup, ready, waiting string) {
	if setup.Without == "" {
		say.Printf(deps.stdout, "%s %s. %s\n", name, ready, setup.Needs)

		return
	}

	say.Printf(deps.stdout, "%s %s, but will not start rtly without %s.\n",
		name, waiting, setup.Without)
}

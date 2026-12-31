package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/foldertrust"
	"github.com/rattlery/rtly/internal/say"
)

const (
	wordTrustFolder    = "trust"
	wordUntrustFolder  = "untrust"
	wordTrustedFolders = "trusted"
	trustArgs          = 2
)

var errCovered = errors.New("trusted through")

func editorTrustCmd(ctx context.Context, deps env, args []string) error {
	word, rest := args[0], args[1:]
	if len(args) > trustArgs || word == wordTrustedFolders && len(rest) > 0 {
		return usageError(cmdEditor + " " + word + " was given too much. " + usageOf(cmdEditor))
	}

	folder := "."
	if len(rest) == 1 {
		folder = rest[0]
	}

	switch word {
	case wordTrustFolder:
		return trustFolder(ctx, deps, folder)
	case wordUntrustFolder:
		return untrustFolder(ctx, deps, folder)
	default:
		return listTrusted(deps)
	}
}

func trustFolder(ctx context.Context, deps env, folder string) error {
	change, err := foldertrust.Add(ctx, folder)
	if err != nil {
		return fmt.Errorf("trusting a folder: %w", err)
	}

	if change.Done {
		say.Printf(deps.stdout, "Trusted %s. Your editor may now run code from this folder and "+
			"everything in it, such as proofs and tests.\nTo take it back, run `rtly editor untrust` "+
			"in that folder.\n", foldertrust.Shown(change.Folder))
	} else {
		say.Printf(deps.stdout, "%s is already trusted.\n", foldertrust.Shown(change.Folder))
	}

	if warning := foldertrust.Warning(change.Folder); warning != "" {
		say.Printf(deps.stdout, "%s\n", warning)
	}

	absolute, err := filepath.Abs(folder)
	if err != nil {
		return fmt.Errorf("trusting a folder: %w", err)
	}

	if root := bazel.RunDir(bazel.ProjectDir(absolute)); !foldertrust.Covers(root) {
		say.Printf(deps.stdout, "This project is run from %s, which is not trusted, so nothing "+
			"is run yet. Trust that folder if you mean to.\n", foldertrust.Shown(root))
	}

	return nil
}

func untrustFolder(ctx context.Context, deps env, folder string) error {
	change, err := foldertrust.Remove(ctx, folder)
	name, cover := foldertrust.Shown(change.Folder), foldertrust.Shown(change.Cover)

	switch {
	case err != nil:
		return fmt.Errorf("untrusting a folder: %w", err)
	case change.Cover != "" && !change.Done:
		return fmt.Errorf("%s is still %w %s. Nothing was changed. "+
			"Run `rtly editor untrust` in that folder", name, errCovered, cover)
	case change.Cover != "":
		say.Printf(deps.stdout, "%s is off the list, but still trusted through %s.\n", name, cover)
	case change.Done:
		say.Printf(deps.stdout, "%s is no longer trusted.\n", name)
	default:
		say.Printf(deps.stdout, "%s was not trusted.\n", name)
	}

	return nil
}

func listTrusted(deps env) error {
	folders, err := foldertrust.List()
	if err != nil {
		return fmt.Errorf("listing trusted folders: %w", err)
	}

	if len(folders) == 0 {
		say.Printf(deps.stdout, "No folder is trusted.\n")
	}

	for _, folder := range folders {
		say.Printf(deps.stdout, "%s\n", foldertrust.Shown(folder))
	}

	return nil
}

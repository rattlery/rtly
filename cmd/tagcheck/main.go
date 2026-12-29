// Command tagcheck refuses a version tag that origin lacks while a plugin manifest states another version.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
)

var errVersion = errors.New("set the version in every plugin manifest before tagging")

func manifests() []string {
	return []string{
		"claude-plugin/.claude-plugin/plugin.json",
		"claude-plugin/.cursor-plugin/plugin.json",
		"claude-plugin/plugin.json",
		"directory-plugin/.claude-plugin/plugin.json",
	}
}

func main() {
	err := check(context.Background())
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "tagcheck:", err)

		os.Exit(1)
	}
}

func check(ctx context.Context) error {
	local, err := git(ctx, "tag", "--list", "v*")
	if err != nil || len(local) == 0 {
		return err
	}

	pushed, err := git(ctx, "ls-remote", "--refs", "--tags", "origin")
	if err != nil {
		return err
	}

	for tag := range strings.FieldsSeq(string(local)) {
		if slices.Contains(strings.Fields(string(pushed)), "refs/tags/"+tag) {
			continue
		}

		for _, file := range manifests() {
			err = agrees(ctx, tag, file)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

func agrees(ctx context.Context, tag, file string) error {
	raw, err := git(ctx, "show", tag+":"+file)
	if err != nil {
		return err
	}

	var manifest struct {
		Version string `json:"version"`
	}

	err = json.Unmarshal(raw, &manifest)
	if err != nil {
		return fmt.Errorf("%s at %s: %w", file, tag, err)
	}

	if "v"+manifest.Version != tag {
		return fmt.Errorf("tag %s: %s says %s: %w", tag, file, manifest.Version, errVersion)
	}

	return nil
}

func git(ctx context.Context, args ...string) ([]byte, error) {
	//nolint:gosec // our own git arguments
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}

	return out, nil
}

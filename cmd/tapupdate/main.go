// Command tapupdate puts the formula of a published rtly release into the Homebrew tap. CI runs it.
package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/rattlery/core/release"
)

const (
	source  = "rattlery/rtly"
	tap     = "rattlery/homebrew-tap"
	formula = "Formula/rtly.rb"
)

var errUsage = errors.New("usage: tapupdate <vX.Y.Z>")

type runner func(ctx context.Context, args ...string) ([]byte, error)

func main() {
	err := update(context.Background(), os.Args[1:], gh)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "tapupdate:", err)

		os.Exit(1)
	}
}

func gh(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", args...) //nolint:gosec // fixed program, checked tag
	cmd.Stderr = os.Stderr

	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh %s %s: %w", args[0], args[1], err)
	}

	return out, nil
}

func update(ctx context.Context, args []string, run runner) error {
	if len(args) != 1 || !release.ValidEntry("rtly", args[0]) {
		return errUsage
	}

	tag := args[0]
	version := strings.TrimPrefix(tag, "v")
	branch := "rtly-" + version
	title := "Brew formula update for rtly version " + tag
	contents := "repos/" + tap + "/contents/" + formula

	body, err := run(ctx, "release", "download", tag,
		"--repo", source, "--pattern", "rtly.rb", "--output", "-")
	if err != nil {
		return err
	}

	head, err := run(ctx, "api", "repos/"+tap+"/git/ref/heads/main", "--jq", ".object.sha")
	if err != nil {
		return err
	}

	old, err := run(ctx, "api", contents, "--jq", ".sha")
	if err != nil {
		return err
	}

	for _, step := range [][]string{
		{
			"api", "repos/" + tap + "/git/refs",
			"-f", "ref=refs/heads/" + branch, "-f", "sha=" + strings.TrimSpace(string(head)),
		},
		{
			"api", "--method", "PUT", contents,
			"-f", "message=" + title, "-f", "branch=" + branch,
			"-f", "sha=" + strings.TrimSpace(string(old)),
			"-f", "content=" + base64.StdEncoding.EncodeToString(body),
		},
		{
			"pr", "create", "--repo", tap, "--base", "main", "--head", branch,
			"--title", title, "--body", title,
		},
		{"pr", "merge", branch, "--repo", tap, "--auto", "--squash"},
	} {
		_, err = run(ctx, step...)
		if err != nil {
			return err
		}
	}

	return nil
}

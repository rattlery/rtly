package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	committer = "Aurelio"
	mail      = "19254254+Aureliolo@users.noreply.github.com"
)

var errRebuilt = errors.New("git did not rebuild the tree GitHub made")

type signedCommit struct {
	sha, date, signature string
}

type signer struct {
	upstream string
	env      []string
}

func (s signer) sign(
	ctx context.Context,
	head, tree, listing, message string,
) (signedCommit, error) {
	made := signedCommit{sha: "", date: "", signature: ""}

	folder, err := os.MkdirTemp("", "rtly-sign-*")
	if err != nil {
		return made, fmt.Errorf("make a folder to sign in: %w", err)
	}

	defer os.RemoveAll(folder) //nolint:errcheck // a temporary folder

	now := time.Now().UTC().Truncate(time.Second)
	stamp := "@" + strconv.FormatInt(now.Unix(), 10) + " +0000"
	env := append(append(os.Environ(), s.env...),
		"GIT_AUTHOR_NAME="+committer, "GIT_AUTHOR_EMAIL="+mail, "GIT_AUTHOR_DATE="+stamp,
		"GIT_COMMITTER_NAME="+committer, "GIT_COMMITTER_EMAIL="+mail, "GIT_COMMITTER_DATE="+stamp)

	git := func(input string, args ...string) (string, error) {
		//nolint:gosec // fixed program
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", folder}, args...)...)
		cmd.Env, cmd.Stdin, cmd.Stderr = env, strings.NewReader(input), os.Stderr

		out, runErr := cmd.Output()
		if runErr != nil {
			return "", fmt.Errorf("git %s: %w", args[0], runErr)
		}

		return string(out), nil
	}

	made.date = now.Format(time.RFC3339)

	made.sha, err = commitTree(git, s.upstream, head, tree, listing, message)
	if err != nil {
		return made, err
	}

	object, err := git("", "cat-file", "commit", made.sha)
	made.signature = signatureOf(object)

	return made, err
}

func commitTree(
	git func(string, ...string) (string, error),
	upstream, head, tree, listing, message string,
) (string, error) {
	_, err := git("", "init", "--quiet", "--bare")
	if err != nil {
		return "", err
	}

	_, err = git("", "fetch", "--quiet", "--depth=1", "--filter=tree:0", upstream, head)
	if err != nil {
		return "", err
	}

	built, err := git(listing, "mktree", "--missing")
	if err != nil || strings.TrimSpace(built) != tree {
		return "", errors.Join(errRebuilt, err)
	}

	sha, err := git(message, "commit-tree", "-S", tree, "-p", head, "-F", "-")

	return strings.TrimSpace(sha), err
}

func signatureOf(object string) string {
	_, after, _ := strings.Cut(object, "\ngpgsig ")
	lines := strings.Split(after, "\n")
	signature := []string{lines[0]}

	for _, line := range lines[1:] {
		rest, continued := strings.CutPrefix(line, " ")
		if !continued {
			break
		}

		signature = append(signature, rest)
	}

	return strings.Join(signature, "\n")
}

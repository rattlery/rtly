package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	watchEvery  = 3 * time.Minute
	watchRounds = 115
	needsUs     = "Author-Not-Authorized Blocked-InstallerType Changes-Requested Error-Hash-Mismatch " +
		"Error-Installer-Availability Installer-Issue Manifest-Content-Incomplete Needs-Author-Feedback " +
		"Needs-CLA Needs-CLA-Overdue Network-Blocker PUA-Detection Package-Metadata-Invalid " +
		"Resolution-Duplicate Unexpected-File Upgrade-Issue Validation-Merge-Conflict Validation-Shell-Execute"
	commitOnto = `mutation($input: CreateCommitOnBranchInput!) {` +
		` createCommitOnBranch(input: $input) { commit { oid } } }`
)

var (
	errClosed = errors.New("the pull request was closed without being merged")
	errFailed = errors.New("winget-pkgs refused the pull request or needs us")
	errUnseen = errors.New("the pull request could not be read")
)

func branchOf(version string) string { return strings.ToLower(packageID) + "-" + version }

// An open pull request from our own branch ends the run green, before anything is written.
func ours(ctx context.Context, version string, tools *wingetTools) (bool, error) {
	account, err := answer(ctx, tools.run, "api", "user", "--jq", ".login")
	if err != nil {
		return false, err
	}

	url, err := answer(
		ctx,
		tools.run,
		"api",
		"repos/"+community+"/pulls?state=open&head="+account+":"+branchOf(
			version,
		),
		"--jq",
		".[].html_url",
	)
	if err != nil || url == "" {
		return false, err
	}

	return true, say(
		tools.out,
		"Our pull request for this version is already open, nothing was touched.\n"+
			"Pull request: "+url,
	)
}

func submit(ctx context.Context, next *offer, tools *wingetTools) error {
	// GitHub answers with the fork the token's account already has, or makes one.
	fork, err := answer(ctx, tools.run, "api", "--method", "POST", "repos/"+community+"/forks",
		"-F", "default_branch_only=true", "--jq", ".full_name")
	if err != nil {
		return err
	}

	next.account, _, _ = strings.Cut(fork, "/")
	next.tested, next.armless = tools.passed, tools.armless

	folder, err := os.MkdirTemp("", "rtly-winget-*")
	if err != nil {
		return fmt.Errorf("make a folder for the manifests: %w", err)
	}

	defer os.RemoveAll(folder) //nolint:errcheck // a temporary folder

	found, err := propose(ctx, next, folder, tools)
	if err != nil {
		return err
	}

	err = say(tools.out, "Title: "+found.title+"\n\n"+found.body)
	if err != nil {
		return err
	}

	branch := branchOf(next.version)

	err = push(ctx, fork, branch, found, tools)
	if err != nil {
		return err
	}

	opened, err := answer(ctx, tools.run, "pr", "create", "--repo", community, "--base", "master",
		"--head", next.account+":"+branch, "--title", found.title, "--body", found.body)
	if err != nil {
		return err
	}

	for _, other := range next.others {
		err = say(
			tools.out,
			"Another pull request is still open in "+community+", left as it is: "+other,
		)
		if err != nil {
			return err
		}
	}

	return say(tools.out, "Pull request: "+opened)
}

func answer(ctx context.Context, run runner, args ...string) (string, error) {
	text, err := run(ctx, args...)

	return strings.TrimSpace(string(text)), err
}

func say(out io.Writer, line string) error {
	_, err := fmt.Fprintln(out, line)
	if err != nil {
		return fmt.Errorf("print: %w", err)
	}

	return nil
}

// The branch starts at the fork's own master: upstream's newer workflow files would need a token
// with the workflow scope.
func forkHead(ctx context.Context, fork string, tools *wingetTools) (string, error) {
	var (
		head string
		err  error
	)

	for range forkTries {
		head, err = answer(ctx, tools.run, "api", "repos/"+fork+"/git/ref/heads/master",
			"--jq", ".object.sha")
		if err == nil {
			return head, nil
		}

		tools.wait(settle)
	}

	return "", err
}

// A commit made through createCommitOnBranch is signed by GitHub.
func push(ctx context.Context, fork, branch string, found *proposal, tools *wingetTools) error {
	head, err := forkHead(ctx, fork, tools)
	if err != nil {
		return err
	}

	err = branchAt(
		ctx,
		tools.run,
		&change{repo: fork, branch: branch, title: found.title, files: nil},
		head,
	)
	if err != nil {
		return err
	}

	args := []string{
		"api", "graphql", "-f", "query=" + commitOnto,
		"-f", "input[branch][repositoryNameWithOwner]=" + fork,
		"-f", "input[branch][branchName]=" + branch,
		"-f", "input[expectedHeadOid]=" + head,
		"-f", "input[message][headline]=" + found.title,
		"--jq", ".data.createCommitOnBranch.commit.oid",
	}
	for _, held := range found.files {
		args = append(
			args,
			"-f",
			"input[fileChanges][additions][][path]="+held.path,
			"-f",
			"input[fileChanges][additions][][contents]="+base64.StdEncoding.EncodeToString(
				held.body,
			),
		)
	}

	commit, err := answer(ctx, tools.run, args...)
	if err != nil {
		return err
	}

	verified, err := answer(ctx, tools.run, "api", "repos/"+fork+"/commits/"+commit,
		"--jq", ".commit.verification.verified")
	if err != nil || verified != "true" {
		return errors.Join(fmt.Errorf("%w: %s", errUnverified, commit), err)
	}

	return nil
}

type label struct {
	Name string `json:"name"`
}

type pull struct {
	State  string  `json:"state"`
	Labels []label `json:"labels"`
}

func (p *pull) labels() []string {
	names := make([]string, 0, len(p.Labels))
	for _, held := range p.Labels {
		names = append(names, held.Name)
	}

	return names
}

func look(ctx context.Context, url string, run runner) (*pull, error) {
	text, err := run(ctx, "pr", "view", url, "--json", "state,labels")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnseen, err)
	}

	seen := &pull{State: "", Labels: nil}

	err = json.Unmarshal(text, seen)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnseen, err)
	}

	return seen, nil
}

// The labels of winget-pkgs that refuse a pull request or wait for its author. Internal-Error labels are
// retried upstream, and a Waived label lifts the one it names.
func refuses(name string, all []string) bool {
	if strings.HasPrefix(name, "Waived-") || strings.HasPrefix(name, "Internal-Error") ||
		slices.Contains(all, "Waived-"+name) {
		return false
	}

	return strings.HasSuffix(name, "-Error") || strings.HasSuffix(name, "-Failed") ||
		slices.Contains(strings.Fields(needsUs), name)
}

func verdict(seen *pull, url string) (string, error) {
	all := seen.labels()
	failed := slices.DeleteFunc(
		seen.labels(),
		func(name string) bool { return !refuses(name, all) },
	)

	switch {
	case seen.State == "MERGED":
		return "Merged: " + url, nil
	case seen.State == "CLOSED":
		return "", fmt.Errorf("%w: %s, labels: %s", errClosed, url, strings.Join(all, ", "))
	case len(failed) > 0:
		return "", fmt.Errorf("%w: %s, labels: %s", errFailed, url, strings.Join(failed, ", "))
	default:
		return "", nil
	}
}

// A failed read is tried again at the next round, and only a last one is an error.
func watch(ctx context.Context, url string, tools *wingetTools) error {
	err := say(tools.out, "Pull request: "+url)
	if err != nil {
		return err
	}

	var (
		seen    *pull
		readErr error
	)

	for range watchRounds {
		seen, readErr = look(ctx, url, tools.run)
		if readErr == nil {
			done, failed := verdict(seen, url)
			if failed != nil {
				return failed
			}

			if done != "" {
				return say(tools.out, done)
			}
		}

		tools.wait(watchEvery)
	}

	if readErr != nil {
		return readErr
	}

	return say(tools.out, "Still open after 345 minutes, which is not a failure, with the labels: "+
		strings.Join(seen.labels(), ", ")+"\nLook again with: gh pr view "+url)
}

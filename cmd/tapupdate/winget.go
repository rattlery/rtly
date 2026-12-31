package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
	"github.com/rattlery/rtly/internal/fetch"
)

const (
	community = "microsoft/winget-pkgs"
	forkOwner = "Aureliolo"
	fork      = forkOwner + "/winget-pkgs"
	packageID = "Rattlery.rtly"
	manifests = "manifests/r/Rattlery/rtly"
	raw       = "Accept: application/vnd.github.raw"
	private   = 0o600
	folders   = 0o750
)

var (
	errUnreleased = errors.New("not a published release")
	errNotNewer   = errors.New("winget already has this version or a newer one")
	errOpen       = errors.New("a pull request for this version is already open")
	errZip        = errors.New("the released zip does not match the signed checksums")
	errManifest   = errors.New("the newest winget manifest is not as expected")
	errTemplate   = errors.New("the pull request template of winget-pkgs has changed")
	errUntested   = errors.New("not a successful winget run for this version")
	errUnverified = errors.New(
		"GitHub does not show the pushed commit as verified, so no pull request was opened",
	)
)

type wingetTools struct {
	run      runner
	validate func(ctx context.Context, folder string) (bool, error)
	sign     func(ctx context.Context, head, tree, listing, message string) (signedCommit, error)
	out      io.Writer
}

type offer struct {
	tag, version, previous, date, hash, tested string
}

type answers struct {
	schema    string
	validated bool
}

type proposal struct {
	title, body string
	files       []file
}

type mode struct {
	folder, tested string
	submit         bool
}

func wingetMode(args []string) (mode, error) {
	chosen := mode{folder: "", tested: "", submit: false}
	if len(args) == 0 || !release.ValidEntry("rtly", args[0]) {
		return chosen, errUsage
	}

	flags := flag.NewFlagSet("winget", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.BoolVar(&chosen.submit, "submit", false, "")
	flags.StringVar(&chosen.folder, "dry-run", "", "")
	flags.StringVar(&chosen.tested, "tested-run", "", "")

	err := flags.Parse(args[1:])
	if err != nil || flags.NArg() != 0 || chosen.submit && chosen.folder != "" {
		return chosen, errUsage
	}

	return chosen, nil
}

func winget(ctx context.Context, args []string, tools *wingetTools, keys []hybrid.PublicKey) error {
	chosen, err := wingetMode(args)
	if err != nil {
		return err
	}

	next, err := newOffer(ctx, args[0], tools.run, keys)
	if err != nil {
		return err
	}

	if chosen.tested != "" {
		err = testedRun(ctx, chosen.tested, next.version, tools.run)
		if err != nil {
			return err
		}

		next.tested = chosen.tested
	}

	folder := chosen.folder
	if folder == "" {
		temporary, tempErr := os.MkdirTemp("", "rtly-winget-*")
		if tempErr != nil {
			return fmt.Errorf("make a folder for the manifests: %w", tempErr)
		}

		defer os.RemoveAll(temporary) //nolint:errcheck // a temporary folder

		folder = temporary
	}

	found, err := propose(ctx, next, folder, tools)
	if err != nil {
		return err
	}

	if chosen.folder != "" {
		return keep(found, folder, tools.out)
	}

	return send(ctx, next, found, chosen, tools)
}

// The run's title carries its version, since GitHub does not report a run's inputs.
func testedRun(ctx context.Context, url, version string, run runner) error {
	id, ok := strings.CutPrefix(url, "https://github.com/"+source+"/actions/runs/")
	if !ok || id == "" || strings.Trim(id, "0123456789") != "" {
		return fmt.Errorf("%w: %s", errUntested, url)
	}

	text, err := run(ctx, "run", "view", id, "--repo", source,
		"--json", "conclusion,displayTitle,event,workflowName")
	if err != nil {
		return fmt.Errorf("%w: %s: %w", errUntested, url, err)
	}

	var held struct {
		Conclusion   string `json:"conclusion"`
		DisplayTitle string `json:"displayTitle"`
		Event        string `json:"event"`
		WorkflowName string `json:"workflowName"`
	}

	err = json.Unmarshal(text, &held)
	if err != nil || held.Conclusion != "success" || held.Event != "workflow_dispatch" ||
		held.WorkflowName != "winget" || held.DisplayTitle != "winget "+version {
		return fmt.Errorf("%w: %s", errUntested, url)
	}

	return nil
}

func newOffer(
	ctx context.Context,
	tag string,
	run runner,
	keys []hybrid.PublicKey,
) (*offer, error) {
	next := &offer{
		tag:      tag,
		version:  strings.TrimPrefix(tag, "v"),
		previous: "",
		date:     "",
		hash:     "",
		tested:   "",
	}

	var err error

	next.date, err = releaseDate(ctx, tag, run)
	if err != nil {
		return nil, err
	}

	next.previous, err = newestOffered(ctx, run)
	if err != nil {
		return nil, err
	}

	if !fetch.IsNewer(next.version, next.previous) {
		return nil, fmt.Errorf("%w: it has %s", errNotNewer, next.previous)
	}

	err = noneOpen(ctx, next.version, run)
	if err != nil {
		return nil, err
	}

	next.hash, err = zipHash(ctx, tag, run, keys)

	return next, err
}

func releaseDate(ctx context.Context, tag string, run runner) (string, error) {
	text, err := run(
		ctx,
		"release",
		"view",
		tag,
		"--repo",
		source,
		"--json",
		"isDraft,isPrerelease,publishedAt",
	)
	if err != nil {
		return "", fmt.Errorf("%w: %s: %w", errUnreleased, tag, err)
	}

	var held struct {
		PublishedAt  time.Time `json:"publishedAt"`
		IsDraft      bool      `json:"isDraft"`
		IsPrerelease bool      `json:"isPrerelease"`
	}

	err = json.Unmarshal(text, &held)
	if err != nil || held.IsDraft || held.IsPrerelease || held.PublishedAt.IsZero() {
		return "", fmt.Errorf("%w: %s", errUnreleased, tag)
	}

	return held.PublishedAt.UTC().Format(time.DateOnly), nil
}

func names(ctx context.Context, folder string, run runner) ([]string, error) {
	text, err := run(ctx, "api", "repos/"+community+"/contents/"+folder, "--jq", ".[].name")

	return strings.Fields(string(text)), err
}

func newestOffered(ctx context.Context, run runner) (string, error) {
	versions, err := names(ctx, manifests, run)
	if err != nil {
		return "", err
	}

	newest := ""

	for _, version := range versions {
		if newest == "" || fetch.IsNewer(version, newest) {
			newest = version
		}
	}

	if newest == "" {
		return "", fmt.Errorf("%w: there is none", errManifest)
	}

	return newest, nil
}

func noneOpen(ctx context.Context, version string, run runner) error {
	text, err := run(
		ctx,
		"pr",
		"list",
		"--repo",
		community,
		"--state",
		"open",
		"--search",
		packageID+" in:title",
		"--json",
		"title,url",
		"--jq",
		`.[] | .title + " " + .url`,
	)
	if err != nil {
		return err
	}

	for line := range strings.SplitSeq(string(text), "\n") {
		if slices.Contains(strings.Fields(line), version) {
			return fmt.Errorf("%w: %s", errOpen, line)
		}
	}

	return nil
}

func zipHash(ctx context.Context, tag string, run runner, keys []hybrid.PublicKey) (string, error) {
	sums, err := signedSums(ctx, tag, run, keys)
	if err != nil {
		return "", err
	}

	zip, err := asset(ctx, tag, windows, run)
	if err != nil {
		return "", err
	}

	sum := sha256.Sum256(zip)
	if hex.EncodeToString(sum[:]) != sums[windows] {
		return "", fmt.Errorf("%w: %s", errZip, windows)
	}

	return strings.ToUpper(sums[windows]), nil
}

func propose(
	ctx context.Context,
	next *offer,
	folder string,
	tools *wingetTools,
) (*proposal, error) {
	found := &proposal{title: "Update: " + packageID + " to " + next.version, body: "", files: nil}

	var err error

	found.files, err = updated(ctx, next, tools.run)
	if err != nil {
		return nil, err
	}

	target, err := lay(found.files, folder)
	if err != nil {
		return nil, err
	}

	checked := answers{schema: schemaOf(found.files), validated: false}

	checked.validated, err = tools.validate(ctx, target)
	if err != nil {
		return nil, err
	}

	checked.validated = checked.validated || next.tested != ""

	found.body, err = pullBody(ctx, next, checked, tools.run)

	return found, err
}

func updated(ctx context.Context, next *offer, run runner) ([]file, error) {
	listed, err := names(ctx, manifests+"/"+next.previous, run)
	if err != nil {
		return nil, err
	}

	files, dated, hashed := []file{}, false, false

	for _, name := range listed {
		old, readErr := run(ctx, "api",
			"repos/"+community+"/contents/"+manifests+"/"+next.previous+"/"+name, "-H", raw)
		if readErr != nil {
			return nil, readErr
		}

		text := rewrite(string(old), next)
		dated = dated || strings.Contains(text, "\nReleaseDate: "+next.date)
		hashed = hashed || strings.Contains(text, "InstallerSha256: "+next.hash) &&
			strings.Contains(text, "InstallerUrl: "+download(next.tag, windows))

		files = append(files, file{manifests + "/" + next.version + "/" + name, []byte(text)})
	}

	if !dated || !hashed {
		return nil, fmt.Errorf("%w: no release date, address or hash to replace", errManifest)
	}

	return files, nil
}

// winget validate takes a folder that holds nothing but the manifests.
func lay(files []file, folder string) (string, error) {
	target := ""

	for _, next := range files {
		path := filepath.Join(folder, filepath.FromSlash(next.path))
		target = filepath.Dir(path)

		err := os.MkdirAll(target, folders)
		if err == nil {
			err = os.WriteFile(path, next.body, private)
		}

		if err != nil {
			return "", fmt.Errorf("write %s: %w", path, err)
		}
	}

	return target, nil
}

func schemaOf(files []file) string {
	for _, held := range files {
		if _, after, ok := strings.Cut(string(held.body), "\nManifestVersion: "); ok {
			return strings.TrimSpace(after)
		}
	}

	return ""
}

func rewrite(old string, next *offer) string {
	text := strings.ReplaceAll(
		old,
		"PackageVersion: "+next.previous,
		"PackageVersion: "+next.version,
	)
	text = strings.ReplaceAll(text, "/v"+next.previous, "/v"+next.version)
	text = regexp.MustCompile(`(?m)^ReleaseDate: \S+`).
		ReplaceAllString(text, "ReleaseDate: "+next.date)

	return regexp.MustCompile(`InstallerSha256: [0-9A-Fa-f]{64}`).
		ReplaceAllString(text, "InstallerSha256: "+next.hash)
}

// Only the boxes this run can answer are ticked.
func pullBody(ctx context.Context, next *offer, checked answers, run runner) (string, error) {
	template, err := run(
		ctx,
		"api",
		"repos/"+community+"/contents/.github/PULL_REQUEST_TEMPLATE.md",
		"-H",
		raw,
	)
	if err != nil {
		return "", err
	}

	ticks := []string{"Contributor License Agreement", "other open", "only modifies one"}
	note := "`winget validate` was not run, and I did not try this manifest with `winget install`."

	if checked.validated {
		major := checked.schema[:max(0, strings.LastIndex(checked.schema, "."))]
		ticks = append(ticks, "Validated manifest locally", "["+major+" schema]")
		note = "I did not try this manifest with `winget install` before opening this pull request."
	}

	if next.tested != "" {
		ticks = append(ticks, "Tested manifest locally")
		note = "I tested install, upgrade and uninstall with these manifests on a GitHub hosted " +
			"Windows runner, with the Windows prompt for downloaded programs turned off because " +
			"nobody can answer it there: " + next.tested
	}

	description := "I am the publisher of rtly. This updates " + packageID + " from " + next.previous +
		" to " + next.version + ". Only the version, the links that name it, the installer hash and " +
		"the release date change.\n\nRelease notes: https://github.com/" + source + "/releases/tag/" +
		next.tag + "\n\n" + note

	body, err := fill(string(template), ticks, description)
	if next.tested != "" {
		body = regexp.MustCompile(`(?m)^- \[x\] (Tested|Validated) manifest locally.*`).
			ReplaceAllString(body, "${0} (on the GitHub hosted runner above)")
	}

	return body, err
}

func fill(template string, ticks []string, description string) (string, error) {
	lines, described := []string{}, false

	for line := range strings.SplitSeq(strings.ReplaceAll(template, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "<!--") || strings.HasPrefix(trimmed, "- Resolves #[") {
			continue
		}

		if box, open := strings.CutPrefix(line, "- [ ] "); open &&
			slices.ContainsFunc(
				ticks,
				func(tick string) bool { return strings.Contains(box, tick) },
			) {
			line = "- [x] " + box
		}

		lines = append(lines, line)

		if strings.HasPrefix(line, "## ") && strings.HasSuffix(trimmed, "Description") {
			lines, described = append(lines, "", description), true
		}
	}

	if !described {
		return "", errTemplate
	}

	return strings.TrimSpace(strings.Join(lines, "\n")) + "\n", nil
}

func validate(ctx context.Context, folder string) (bool, error) {
	program, err := exec.LookPath("winget")
	if err != nil {
		return false, nil //nolint:nilerr // the pull request then says it was not run
	}

	//nolint:gosec // fixed program
	cmd := exec.CommandContext(ctx, program, "validate", "--manifest", folder)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr

	err = cmd.Run()
	if err != nil {
		return false, fmt.Errorf("winget validate: %w", err)
	}

	return true, nil
}

func keep(found *proposal, folder string, out io.Writer) error {
	for name, text := range map[string]string{"title.txt": found.title + "\n", "body.md": found.body} {
		path := filepath.Join(folder, name)

		err := os.WriteFile(path, []byte(text), private)
		if err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
	}

	names := []string{"title.txt", "body.md"}
	for _, held := range found.files {
		names = append(names, held.path)
	}

	_, err := fmt.Fprintf(
		out,
		"Dry run: nothing was pushed. Written to %s:\n%s\n",
		folder,
		strings.Join(names, "\n"),
	)
	if err != nil {
		return fmt.Errorf("print the file names: %w", err)
	}

	return nil
}

func show(out io.Writer, found *proposal, last string) error {
	_, err := fmt.Fprintf(out, "Title: %s\n\n%s\n%s\n", found.title, found.body, last)
	if err != nil {
		return fmt.Errorf("print the pull request: %w", err)
	}

	return nil
}

func send(
	ctx context.Context,
	next *offer,
	found *proposal,
	chosen mode,
	tools *wingetTools,
) error {
	branch := strings.ToLower(packageID) + "-" + next.version

	err := push(ctx, branch, found, tools)
	if err != nil {
		return err
	}

	if !chosen.submit {
		again := next.tag + " --submit"
		if next.tested != "" {
			again += " --tested-run " + next.tested
		}

		return show(tools.out, found, "Pushed "+branch+" to "+fork+
			". No pull request was opened. To open it: go run ./cmd/tapupdate winget "+again)
	}

	url, err := tools.run(ctx, "pr", "create", "--repo", community, "--base", "master",
		"--head", forkOwner+":"+branch, "--title", found.title, "--body", found.body)
	if err != nil {
		return err
	}

	return show(tools.out, found, "Opened "+strings.TrimSpace(string(url)))
}

// The branch starts at the head of winget-pkgs, which its fork can name without a sync or a clone.
func push(ctx context.Context, branch string, found *proposal, tools *wingetTools) error {
	run := tools.run
	call := func(args ...string) (string, error) {
		text, err := run(ctx, append([]string{"api"}, args...)...)

		return strings.TrimSpace(string(text)), err
	}

	head, err := call("repos/"+community+"/git/ref/heads/master", "--jq", ".object.sha")
	if err != nil {
		return err
	}

	base, err := call("repos/"+fork+"/git/commits/"+head, "--jq", ".tree.sha")
	if err != nil {
		return err
	}

	args := []string{"repos/" + fork + "/git/trees", "--jq", ".sha", "-f", "base_tree=" + base}
	for _, f := range found.files {
		args = append(args, "-f", "tree[][path]="+f.path, "-f", "tree[][mode]=100644",
			"-f", "tree[][type]=blob", "-f", "tree[][content]="+string(f.body))
	}

	tree, err := call(args...)
	if err != nil {
		return err
	}

	commit, err := signed(ctx, head, tree, found.title, tools)
	if err != nil {
		return err
	}

	err = branchAt(
		ctx,
		run,
		&change{repo: fork, branch: branch, title: found.title, files: nil},
		commit,
	)
	if err != nil {
		return err
	}

	verified, err := call("repos/"+fork+"/commits/"+commit, "--jq", ".commit.verification.verified")
	if err != nil || verified != "true" {
		return errors.Join(fmt.Errorf("%w: %s", errUnverified, commit), err)
	}

	return nil
}

// GitHub rebuilds the commit from these fields, so they have to be what git signed.
func signed(ctx context.Context, head, tree, message string, tools *wingetTools) (string, error) {
	listing, err := tools.run(ctx, "api", "repos/"+fork+"/git/trees/"+tree,
		"--jq", `.tree[] | .mode + " " + .type + " " + .sha + "\t" + .path`)
	if err != nil {
		return "", err
	}

	made, err := tools.sign(ctx, head, tree, string(listing), message)
	if err != nil {
		return "", fmt.Errorf("sign the commit: %w", err)
	}

	args := []string{
		"api", "repos/" + fork + "/git/commits", "--jq", ".sha",
		"-f", "message=" + message, "-f", "tree=" + tree, "-f", "parents[]=" + head,
		"-f", "signature=" + made.signature,
	}
	for _, role := range []string{"author", "committer"} {
		args = append(args, "-f", role+"[name]="+committer, "-f", role+"[email]="+mail,
			"-f", role+"[date]="+made.date)
	}

	commit, err := tools.run(ctx, args...)

	return strings.TrimSpace(string(commit)), err
}

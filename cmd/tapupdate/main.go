// Command tapupdate points Homebrew, Scoop and the Nix flake at a published rtly release, which CI runs.
// tapupdate winget offers a release to winget and tapupdate watch follows that pull request, both
// from the winget workflow.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/root"
)

const (
	source  = "rattlery/rtly"
	tap     = "rattlery/homebrew-tap"
	formula = "Formula/rtly.rb"
	bucket  = "bucket/rtly.json"
	flake   = "nix/release.json"
	windows = "rtly_windows_amd64.zip"
	winARM  = "rtly_windows_arm64.zip"
)

var (
	errUsage = errors.New(
		"usage: tapupdate <vX.Y.Z> | winget <vX.Y.Z> (--submit | --dry-run <folder>) | watch <address>",
	)
	errFormula = errors.New("the formula does not match the signed release")
	errMissing = errors.New("the signed checksums lack a file")
)

type runner func(ctx context.Context, args ...string) ([]byte, error)

func main() {
	key, err := root.Builtin()
	if err == nil {
		keys := []hybrid.PublicKey{key}
		err = dispatch(context.Background(), os.Args[1:], keys)
	}

	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "tapupdate:", err)

		os.Exit(1)
	}
}

func dispatch(ctx context.Context, args []string, keys []hybrid.PublicKey) error {
	tools := &wingetTools{
		gh,
		validate,
		time.Sleep,
		os.Stdout,
		"",
		os.Getenv("WINGET_ARM64_UNTESTED") != "",
	}
	if id := os.Getenv("GITHUB_RUN_ID"); id != "" {
		tools.passed = "https://github.com/" + source + "/actions/runs/" + id
	}

	switch {
	case len(args) > 0 && args[0] == "winget":
		return winget(ctx, args[1:], tools, keys)
	case len(args) == 2 && args[0] == "watch":
		return watch(ctx, args[1], tools)
	default:
		return update(ctx, args, gh, keys)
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

func update(ctx context.Context, args []string, run runner, keys []hybrid.PublicKey) error {
	if len(args) != 1 || !release.ValidEntry("rtly", args[0]) {
		return errUsage
	}

	tag := args[0]
	version := strings.TrimPrefix(tag, "v")

	body, sums, err := signedFormula(ctx, tag, run, keys)
	if err != nil {
		return err
	}

	scoop, err := scoopManifest(tag, sums)
	if err != nil {
		return err
	}

	nix, err := flakeRelease(version, sums)
	if err != nil {
		return err
	}

	err = put(ctx, run, &change{
		repo: tap, branch: "rtly-" + version, title: "Brew formula update for rtly version " + tag,
		files: []file{{formula, body}, {bucket, scoop}},
	}, version)
	if err != nil {
		return err
	}

	return put(ctx, run, &change{
		repo: source, branch: "nix-" + version, title: "chore(release): nix hashes for rtly " + tag,
		files: []file{{flake, nix}},
	}, version)
}

type file struct {
	path string
	body []byte
}

type change struct {
	repo, branch, title string
	files               []file
}

type write struct {
	path, sha, content string
}

func put(ctx context.Context, run runner, target *change, version string) error {
	writes, err := pending(ctx, run, target, version)
	if len(writes) == 0 || err != nil {
		return err
	}

	head, err := run(ctx, "api", "repos/"+target.repo+"/git/ref/heads/main", "--jq", ".object.sha")
	if err != nil {
		return err
	}

	err = branchAt(ctx, run, target, strings.TrimSpace(string(head)))
	if err != nil {
		return err
	}

	for _, out := range writes {
		err = commit(ctx, run, target, out)
		if err != nil {
			return err
		}
	}

	return merge(ctx, run, target)
}

func commit(ctx context.Context, run runner, target *change, out write) error {
	call := "api --method PUT repos/" + target.repo + "/contents/" + out.path
	args := append(strings.Fields(call),
		"-f", "message="+target.title, "-f", "branch="+target.branch, "-f", "content="+out.content)

	if out.sha != "" {
		args = append(args, "-f", "sha="+out.sha)
	}

	_, err := run(ctx, args...)

	return err
}

// Nothing is left to write when main holds these files or a higher version.
func pending(ctx context.Context, run runner, target *change, version string) ([]write, error) {
	tree, err := run(
		ctx,
		"api",
		"repos/"+target.repo+"/git/trees/main?recursive=1",
		"--jq",
		".tree[].path",
	)
	if err != nil {
		return nil, err
	}

	held := strings.Split(string(tree), "\n")
	writes := []write{}

	for _, f := range target.files {
		next := write{path: f.path, sha: "", content: base64.StdEncoding.EncodeToString(f.body)}

		if slices.Contains(held, f.path) {
			contents := "repos/" + target.repo + "/contents/" + f.path

			current, readErr := read(ctx, run, contents, version)
			if readErr != nil || !current.older {
				return nil, readErr
			}

			if current.content == next.content {
				continue
			}

			sha, shaErr := run(ctx, "api", contents, "--jq", ".sha")
			if shaErr != nil {
				return nil, shaErr
			}

			next.sha = strings.TrimSpace(string(sha))
		}

		writes = append(writes, next)
	}

	return writes, nil
}

type onMain struct {
	content string
	older   bool
}

func read(ctx context.Context, run runner, contents, version string) (onMain, error) {
	var held onMain

	text, err := run(ctx, "api", contents, "--jq", ".content")
	if err != nil {
		return held, err
	}

	held.content = strings.ReplaceAll(strings.TrimSpace(string(text)), "\n", "")

	body, err := base64.StdEncoding.DecodeString(held.content)
	if err != nil {
		return held, fmt.Errorf("%s: %w", contents, err)
	}

	for line := range strings.SplitSeq(string(body), "\n") {
		line = strings.TrimSuffix(strings.TrimSpace(line), ",")

		for _, prefix := range []string{`version "`, `"version": "`} {
			if number, found := strings.CutPrefix(line, prefix); found {
				held.older = !keeps(strings.TrimSuffix(number, `"`), version)

				return held, nil
			}
		}
	}

	held.older = true

	return held, nil
}

func keeps(held, version string) bool {
	higher := fetch.IsNewer(held, version)
	if higher {
		_, _ = fmt.Fprintf( //nolint:errcheck // a note in the CI log
			os.Stdout, "main holds %s, higher than %s: nothing was written\n", held, version)
	}

	return higher
}

func merge(ctx context.Context, run runner, target *change) error {
	open, err := run(
		ctx,
		"pr",
		"list",
		"--repo",
		target.repo,
		"--head",
		target.branch,
		"--state",
		"open",
		"--json",
		"number",
		"--jq",
		".[].number",
	)
	if err != nil {
		return err
	}

	if strings.TrimSpace(string(open)) == "" {
		_, err = run(
			ctx,
			"pr",
			"create",
			"--repo",
			target.repo,
			"--base",
			"main",
			"--head",
			target.branch,
			"--title",
			target.title,
			"--body",
			target.title,
		)
		if err != nil {
			return err
		}
	}

	_, err = run(ctx, "pr", "merge", target.branch, "--repo", target.repo, "--auto", "--squash")

	return err
}

// An earlier run may have left the branch, which is then moved to head.
func branchAt(ctx context.Context, run runner, target *change, head string) error {
	_, err := run(ctx, "api", "repos/"+target.repo+"/git/refs",
		"-f", "ref=refs/heads/"+target.branch, "-f", "sha="+head)
	if err == nil {
		return nil
	}

	_, moveErr := run(
		ctx,
		"api",
		"--method",
		"PATCH",
		"repos/"+target.repo+"/git/refs/heads/"+target.branch,
		"-f",
		"sha="+head,
		"-F",
		"force=true",
	)
	if moveErr != nil {
		return errors.Join(err, moveErr)
	}

	return nil
}

func download(tag, name string) string {
	return "https://github.com/" + source + "/releases/download/" + tag + "/" + name
}

type scoopFile struct {
	URL  string `json:"url"`
	Hash string `json:"hash"`
}

type scoopArchitecture struct {
	ARM64 *scoopFile `json:"arm64,omitempty"`
	X64   scoopFile  `json:"64bit"`
}

type scoopApp struct {
	Version      string            `json:"version"`
	Description  string            `json:"description"`
	Homepage     string            `json:"homepage"`
	License      string            `json:"license"`
	Architecture scoopArchitecture `json:"architecture"`
	Bin          string            `json:"bin"`
}

func scoopManifest(tag string, sums release.Sums) ([]byte, error) {
	hash, listed := sums[windows]
	if !listed {
		return nil, fmt.Errorf("%w: %s", errMissing, windows)
	}

	arch := scoopArchitecture{X64: scoopFile{URL: download(tag, windows), Hash: hash}, ARM64: nil}
	if armHash, found := sums[winARM]; found {
		arch.ARM64 = &scoopFile{URL: download(tag, winARM), Hash: armHash}
	}

	return encode(&scoopApp{
		Version:      strings.TrimPrefix(tag, "v"),
		Description:  "Package manager for Rattle, like pip, uv or cargo",
		Homepage:     "https://rattlery.dev",
		License:      "Apache-2.0",
		Architecture: arch,
		Bin:          "rtly.exe",
	})
}

type nixFile struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
}

type nixRelease struct {
	Systems map[string]nixFile `json:"systems"`
	Version string             `json:"version"`
}

func flakeRelease(version string, sums release.Sums) ([]byte, error) {
	out := nixRelease{Version: version, Systems: map[string]nixFile{}}

	for system, platform := range map[string]string{
		"x86_64-linux": "linux_amd64", "aarch64-linux": "linux_arm64",
		"x86_64-darwin": "darwin_amd64", "aarch64-darwin": "darwin_arm64",
	} {
		name := "rtly_" + platform + ".tar.gz"
		if hash, listed := sums[name]; listed {
			out.Systems[system] = nixFile{File: name, SHA256: hash}
		}
	}

	return encode(&out)
}

func encode(value any) ([]byte, error) {
	text, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}

	return append(text, '\n'), nil
}

func signedFormula(
	ctx context.Context,
	tag string,
	run runner,
	keys []hybrid.PublicKey,
) ([]byte, release.Sums, error) {
	body, err := asset(ctx, tag, "rtly.rb", run)
	if err != nil {
		return nil, nil, err
	}

	sums, err := signedSums(ctx, tag, run, keys)
	if err != nil {
		return nil, nil, err
	}

	return body, sums, checkFormula(body, tag, sums)
}

func asset(ctx context.Context, tag, name string, run runner) ([]byte, error) {
	return run(
		ctx,
		"release",
		"download",
		tag,
		"--repo",
		source,
		"--pattern",
		name,
		"--output",
		"-",
	)
}

func signedSums(
	ctx context.Context,
	tag string,
	run runner,
	keys []hybrid.PublicKey,
) (release.Sums, error) {
	checksums, err := asset(ctx, tag, "checksums.txt", run)
	if err != nil {
		return nil, err
	}

	envelope, err := asset(ctx, tag, "checksums.txt.sig", run)
	if err != nil {
		return nil, err
	}

	sums, err := release.Verify(keys, tag, checksums, envelope)
	if err != nil {
		return nil, fmt.Errorf("the signature of %s: %w", tag, err)
	}

	return sums, nil
}

// Every url has to be a signed file of this release, followed by its hash, and nothing else may name an address.
func checkFormula(body []byte, tag string, sums release.Sums) error {
	base := `url "https://github.com/` + source + "/releases/download/" + tag + "/"
	want, found := "", false

	for line := range strings.SplitSeq(string(body), "\n") {
		line = strings.TrimSpace(line)

		switch {
		case want != "":
			if line != want {
				return fmt.Errorf("%w: a url is not followed by its signed hash", errFormula)
			}

			want = ""
		case strings.HasPrefix(line, base):
			name := strings.TrimSuffix(strings.TrimPrefix(line, base), `"`)

			hash, listed := sums[name]
			if !listed {
				return fmt.Errorf("%w: %q is not in the signed checksums", errFormula, name)
			}

			want, found = `sha256 "`+hash+`"`, true
		case stray(line):
			return fmt.Errorf("%w: %q", errFormula, line)
		default:
		}
	}

	if !found || want != "" {
		return fmt.Errorf("%w: it has no complete download", errFormula)
	}

	return nil
}

func stray(line string) bool {
	return line != `homepage "https://rattlery.dev"` &&
		(strings.Contains(line, "://") || strings.HasPrefix(line, "sha256"))
}

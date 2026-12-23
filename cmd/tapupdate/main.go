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

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/root"
)

const (
	source  = "rattlery/rtly"
	tap     = "rattlery/homebrew-tap"
	formula = "Formula/rtly.rb"
)

var (
	errUsage   = errors.New("usage: tapupdate <vX.Y.Z>")
	errFormula = errors.New("the formula does not match the signed release")
)

type runner func(ctx context.Context, args ...string) ([]byte, error)

func main() {
	key, err := root.Builtin()
	if err == nil {
		err = update(context.Background(), os.Args[1:], gh, []hybrid.PublicKey{key})
	}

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

func update(ctx context.Context, args []string, run runner, keys []hybrid.PublicKey) error {
	if len(args) != 1 || !release.ValidEntry("rtly", args[0]) {
		return errUsage
	}

	tag := args[0]
	version := strings.TrimPrefix(tag, "v")
	branch := "rtly-" + version
	title := "Brew formula update for rtly version " + tag
	contents := "repos/" + tap + "/contents/" + formula

	body, err := signedFormula(ctx, tag, run, keys)
	if err != nil {
		return err
	}

	wanted := base64.StdEncoding.EncodeToString(body)

	done, err := settled(ctx, run, contents, wanted, version)
	if done || err != nil {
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

	err = branchAt(ctx, run, branch, strings.TrimSpace(string(head)))
	if err != nil {
		return err
	}

	_, err = run(ctx, "api", "--method", "PUT", contents,
		"-f", "message="+title, "-f", "branch="+branch,
		"-f", "sha="+strings.TrimSpace(string(old)), "-f", "content="+wanted)
	if err != nil {
		return err
	}

	return merge(ctx, run, branch, title)
}

// Nothing is left to write when the tap holds this formula or a higher version.
func settled(ctx context.Context, run runner, contents, wanted, version string) (bool, error) {
	text, err := run(ctx, "api", contents, "--jq", ".content")
	if err != nil {
		return false, err
	}

	current := strings.ReplaceAll(strings.TrimSpace(string(text)), "\n", "")
	if current == wanted {
		return true, nil
	}

	body, err := base64.StdEncoding.DecodeString(current)
	if err != nil {
		return false, fmt.Errorf("the formula in the tap: %w", err)
	}

	for line := range strings.SplitSeq(string(body), "\n") {
		if held, found := strings.CutPrefix(strings.TrimSpace(line), `version "`); found {
			return keeps(strings.TrimSuffix(held, `"`), version), nil
		}
	}

	return false, nil
}

func keeps(held, version string) bool {
	higher := fetch.IsNewer(held, version)
	if higher {
		_, _ = fmt.Fprintf( //nolint:errcheck // a note in the CI log
			os.Stdout, "the tap holds %s, higher than %s: nothing was written\n", held, version)
	}

	return higher
}

func merge(ctx context.Context, run runner, branch, title string) error {
	open, err := run(ctx, "pr", "list", "--repo", tap, "--head", branch, "--state", "open",
		"--json", "number", "--jq", ".[].number")
	if err != nil {
		return err
	}

	if strings.TrimSpace(string(open)) == "" {
		_, err = run(ctx, "pr", "create", "--repo", tap, "--base", "main", "--head", branch,
			"--title", title, "--body", title)
		if err != nil {
			return err
		}
	}

	_, err = run(ctx, "pr", "merge", branch, "--repo", tap, "--auto", "--squash")

	return err
}

// An earlier run may have left the branch, which is then moved to head.
func branchAt(ctx context.Context, run runner, branch, head string) error {
	_, err := run(ctx, "api", "repos/"+tap+"/git/refs",
		"-f", "ref=refs/heads/"+branch, "-f", "sha="+head)
	if err == nil {
		return nil
	}

	_, moveErr := run(ctx, "api", "--method", "PATCH", "repos/"+tap+"/git/refs/heads/"+branch,
		"-f", "sha="+head, "-F", "force=true")
	if moveErr != nil {
		return errors.Join(err, moveErr)
	}

	return nil
}

func signedFormula(
	ctx context.Context,
	tag string,
	run runner,
	keys []hybrid.PublicKey,
) ([]byte, error) {
	assets := map[string][]byte{}

	for _, name := range []string{"checksums.txt", "checksums.txt.sig", "rtly.rb"} {
		data, err := run(ctx, "release", "download", tag,
			"--repo", source, "--pattern", name, "--output", "-")
		if err != nil {
			return nil, err
		}

		assets[name] = data
	}

	sums, err := release.Verify(keys, tag, assets["checksums.txt"], assets["checksums.txt.sig"])
	if err != nil {
		return nil, fmt.Errorf("the signature of %s: %w", tag, err)
	}

	return assets["rtly.rb"], checkFormula(assets["rtly.rb"], tag, sums)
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

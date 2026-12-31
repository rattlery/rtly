package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
	"github.com/rattlery/rtly/internal/fetch"
)

const (
	releaseRepo = "rattlery/rtly"
	sumsName    = "checksums.txt"
	sigName     = sumsName + ".sig"
)

var (
	errReleaseUsage = errors.New(
		"usage: rootsign release [-key file] [-product rtly|editors] <vX.Y.Z>",
	)
	errIncomplete = errors.New("the draft lacks a file")
)

type runner func(ctx context.Context, args ...string) ([]byte, error)

func gh(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "gh", args...) //nolint:gosec // fixed program, checked tag
	cmd.Stderr = os.Stderr

	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh %s %s: %w", args[0], args[1], err)
	}

	return out, nil
}

type signing struct {
	store   vault
	run     runner
	out     io.Writer
	served  func(context.Context) ([]byte, error)
	builtin hybrid.PublicKey
}

func (s *signing) release(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("release", flag.ContinueOnError)
	keyPaths := flags.String("key", "", "root private key file, default the stored root key")
	name := flags.String("product", string(release.Rtly), "what is released: rtly or editors")

	err := flags.Parse(args)
	if err != nil {
		return fmt.Errorf("flags: %w", err)
	}

	product, tag := release.Product(*name), flags.Arg(0)
	if flags.NArg() != 1 || product.Files(tag) == nil {
		return errReleaseUsage
	}

	sums, err := s.attested(ctx, product, tag)
	if err != nil {
		return err
	}

	if product == release.Rtly {
		err = s.servedIsBuiltIn(ctx, tag)
		if err != nil {
			return err
		}
	}

	envelope, err := s.sign(*keyPaths, product, tag, sums)
	if err != nil {
		return err
	}

	_, _ = fmt.Fprintf( //nolint:errcheck // a note to the operator
		s.out, "signed %s of %s:\n%s", sumsName, tag, sums)

	return s.publish(ctx, product.Repo(), tag, envelope)
}

// Every asset of the draft has to come from the release workflow run for this tag, or nothing is signed.
func (s *signing) attested(
	ctx context.Context, product release.Product, tag string,
) ([]byte, error) {
	dir, err := os.MkdirTemp("", "rootsign-*")
	if err != nil {
		return nil, fmt.Errorf("temp folder: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }() //nolint:errcheck // only downloads are in it

	_, err = s.run(ctx, "release", "download", tag, "--repo", product.Repo(), "--dir", dir)
	if err != nil {
		return nil, err
	}

	assets, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list the draft: %w", err)
	}

	extra := beyondCore(product)

	err = complete(assets, slices.Concat(product.Files(tag), extra.archives, extra.bundles))
	if err != nil {
		return nil, err
	}

	for _, asset := range assets {
		if asset.Name() == sigName {
			continue
		}

		_, err = s.run(ctx, "attestation", "verify", filepath.Join(dir, asset.Name()),
			"--repo", product.Repo(),
			"--signer-workflow", product.Repo()+"/.github/workflows/release.yml",
			"--source-ref", "refs/tags/"+tag,
			"--deny-self-hosted-runners")
		if err != nil {
			return nil, fmt.Errorf(
				"%s was not built by the release workflow for %s: %w",
				asset.Name(),
				tag,
				err,
			)
		}
	}

	return listed(dir, append(product.Listed(tag), extra.archives...))
}

type extraFiles struct{ archives, bundles []string }

// core's release.Product does not name the Intel Mac and Windows arm64 files of rtly.
func beyondCore(product release.Product) extraFiles {
	if product != release.Rtly {
		return extraFiles{archives: nil, bundles: nil}
	}

	return extraFiles{
		archives: []string{"rtly_darwin_amd64.tar.gz", "rtly_windows_arm64.zip"},
		bundles:  []string{"rtly_darwin_amd64.mcpb", "rtly_windows_arm64.mcpb"},
	}
}

// Releases are immutable once published, so a file left out now can never be added.
func complete(assets []os.DirEntry, files []string) error {
	for _, name := range files {
		if !slices.ContainsFunc(assets, func(a os.DirEntry) bool { return a.Name() == name }) {
			return fmt.Errorf("%w: %s", errIncomplete, name)
		}
	}

	return nil
}

func listed(dir string, wanted []string) ([]byte, error) {
	text, err := readFile(filepath.Join(dir, sumsName))
	if err != nil {
		return nil, err
	}

	sums, err := release.ParseSums(text)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", sumsName, err)
	}

	for _, name := range wanted {
		if _, found := sums[name]; !found {
			return nil, fmt.Errorf("%w: %s does not list %s", errIncomplete, sumsName, name)
		}
	}

	for name := range sums {
		data, readErr := readFile(filepath.Join(dir, name))
		if readErr != nil {
			return nil, readErr
		}

		err = sums.Check(name, data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}

	return text, nil
}

func (s *signing) sign(
	keyPaths string, product release.Product, tag string, sums []byte,
) ([]byte, error) {
	signers, err := readSigners(keyPaths, s.builtin, s.store)
	if err != nil {
		return nil, err
	}

	for _, signer := range signers {
		if signer.Public().ID() != s.builtin.ID() {
			continue
		}

		envelope, sealErr := product.Sign(signer, tag, sums)
		if sealErr != nil {
			return nil, fmt.Errorf("sign: %w", sealErr)
		}

		_, err = product.Verify([]hybrid.PublicKey{s.builtin}, tag, sums, envelope)
		if err != nil {
			return nil, fmt.Errorf("verify: %w", err)
		}

		return envelope, nil
	}

	return nil, errNotRoot
}

func (s *signing) publish(ctx context.Context, repo, tag string, envelope []byte) error {
	dir, err := os.MkdirTemp("", "rootsign-*")
	if err != nil {
		return fmt.Errorf("temp folder: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }() //nolint:errcheck // only the signature is in it

	path := filepath.Join(dir, sigName)

	err = os.WriteFile(path, envelope, fileMode)
	if err != nil {
		return fmt.Errorf("write signature: %w", err)
	}

	_, err = s.run(ctx, "release", "upload", tag, path, "--repo", repo, "--clobber")
	if err != nil {
		return err
	}

	latest, err := s.run(ctx, "release", "list", "--repo", repo,
		"--exclude-drafts", "--exclude-pre-releases",
		"--json", "tagName,isLatest", "--jq", ".[] | select(.isLatest) | .tagName")
	if err != nil {
		return err
	}

	edit := []string{"release", "edit", tag, "--repo", repo, "--draft=false"}

	current := strings.TrimPrefix(strings.TrimSpace(string(latest)), "v")
	if current != "" && fetch.IsNewer(current, strings.TrimPrefix(tag, "v")) {
		edit = append(edit, "--latest=false")
		_, _ = fmt.Fprintf( //nolint:errcheck // a note to the operator
			s.out, "v%s stays the latest release\n", current)
	}

	_, err = s.run(ctx, edit...)

	return err
}

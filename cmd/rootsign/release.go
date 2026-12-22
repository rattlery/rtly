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

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
)

const (
	releaseRepo = "rattlery/rtly"
	sumsName    = "checksums.txt"
	sigName     = sumsName + ".sig"
)

var errReleaseUsage = errors.New("usage: rootsign release [-key file] <vX.Y.Z>")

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
	builtin hybrid.PublicKey
}

func (s *signing) release(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("release", flag.ContinueOnError)
	keyPaths := flags.String("key", "", "root private key file, default the stored root key")

	err := flags.Parse(args)
	if err != nil {
		return fmt.Errorf("flags: %w", err)
	}

	tag := flags.Arg(0)
	if flags.NArg() != 1 || !release.ValidEntry("rtly", tag) {
		return errReleaseUsage
	}

	sums, err := s.attested(ctx, tag)
	if err != nil {
		return err
	}

	envelope, err := s.sign(*keyPaths, tag, sums)
	if err != nil {
		return err
	}

	_, _ = fmt.Fprintf( //nolint:errcheck // a note to the operator
		s.out, "signed %s of %s:\n%s", sumsName, tag, sums)

	return s.publish(ctx, tag, envelope)
}

// Every asset of the draft has to come from the release workflow run for this tag, or nothing is signed.
func (s *signing) attested(ctx context.Context, tag string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "rootsign-*")
	if err != nil {
		return nil, fmt.Errorf("temp folder: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }() //nolint:errcheck // only downloads are in it

	_, err = s.run(ctx, "release", "download", tag, "--repo", releaseRepo, "--dir", dir)
	if err != nil {
		return nil, err
	}

	assets, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list the draft: %w", err)
	}

	for _, asset := range assets {
		if asset.Name() == sigName {
			continue
		}

		_, err = s.run(ctx, "attestation", "verify", filepath.Join(dir, asset.Name()),
			"--repo", releaseRepo,
			"--signer-workflow", releaseRepo+"/.github/workflows/release.yml",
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

	return listed(dir)
}

func listed(dir string) ([]byte, error) {
	text, err := readFile(filepath.Join(dir, sumsName))
	if err != nil {
		return nil, err
	}

	sums, err := release.ParseSums(text)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", sumsName, err)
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

func (s *signing) sign(keyPaths, tag string, sums []byte) ([]byte, error) {
	signers, err := readSigners(keyPaths, s.builtin, s.store)
	if err != nil {
		return nil, err
	}

	for _, signer := range signers {
		if signer.Public().ID() != s.builtin.ID() {
			continue
		}

		envelope, sealErr := release.Sign(signer, tag, sums)
		if sealErr != nil {
			return nil, fmt.Errorf("sign: %w", sealErr)
		}

		_, err = release.Verify([]hybrid.PublicKey{s.builtin}, tag, sums, envelope)
		if err != nil {
			return nil, fmt.Errorf("verify: %w", err)
		}

		return envelope, nil
	}

	return nil, errNotRoot
}

func (s *signing) publish(ctx context.Context, tag string, envelope []byte) error {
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

	_, err = s.run(ctx, "release", "upload", tag, path, "--repo", releaseRepo, "--clobber")
	if err != nil {
		return err
	}

	_, err = s.run(ctx, "release", "edit", tag, "--repo", releaseRepo, "--draft=false")

	return err
}

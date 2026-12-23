// Package verify re-checks every row of rtly.lock against the hub.
package verify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

func All(ctx context.Context, hubURL, dir string, notes io.Writer) error {
	client, err := fetch.New(hubURL)
	if err != nil {
		return fmt.Errorf("client: %w", err)
	}

	client.Notes = notes

	return AllWith(ctx, client, dir)
}

func AllWith(ctx context.Context, client *fetch.Client, dir string) error {
	file, err := lock.Read(dir)
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	var failed []error

	for _, row := range file.Packages {
		err := row1(ctx, client, dir, &row)
		if err != nil {
			if !errors.Is(err, fetch.ErrVerify) && !errors.Is(err, fetch.ErrNotInstalled) {
				return err
			}

			failed = append(failed, labelled(&row, err))
		}
	}

	warnOverrides(client.Notes, dir)

	pins := bazel.Check(dir, file)
	if pins != nil {
		failed = append(failed, fetch.Fail(fetch.ErrVerify, pins.Error()))
	}

	return errors.Join(failed...)
}

func warnOverrides(out io.Writer, dir string) {
	if out == nil {
		return
	}

	for _, override := range bazel.Overrides(dir) {
		say.Printf(out, "Warning: MODULE.bazel has a %s: "+
			"Bazel may build something else than rtly checks.\n", override)
	}
}

func labelled(row *lock.Package, err error) error {
	if errors.Is(err, fetch.ErrNotInstalled) {
		return fmt.Errorf("%s@%s %w", row.Name, row.Version, err)
	}

	return fmt.Errorf("%s@%s: %w", row.Name, row.Version, err)
}

func row1(ctx context.Context, client *fetch.Client, dir string, row *lock.Package) error {
	spec, err := fetch.ParseSpec(row.Name)
	if err != nil {
		return fmt.Errorf("%w: %w", fetch.ErrVerify, err)
	}

	hexSum := strings.TrimPrefix(row.SHA256, "sha256:")

	installed := filepath.Join(dir, ".rtly", "pkgs", spec.Owner, spec.Name, row.Version)

	info, err := os.Stat(installed)
	if err != nil || !info.IsDir() {
		return fetch.Fail( //nolint:wrapcheck // worded by fetch
			fetch.ErrNotInstalled, "is not installed: run rtly fetch")
	}

	data, err := fetch.Download(ctx, client, hexSum)
	if err != nil {
		return fmt.Errorf("download: %w", err)
	}

	want := &fetch.Want{
		Spec:    spec,
		Version: row.Version,
		SHA256:  hexSum,
		Size:    int64(len(data)),
		Index:   row.Index,
	}

	_, err = client.CheckLog(ctx, dir, want)
	if err != nil {
		return fmt.Errorf("log: %w", err)
	}

	return sameSource(installed, data)
}

// Changed reports installed files that differ. A row whose archive cannot be read is left to All.
func Changed(
	ctx context.Context,
	client *fetch.Client,
	row *lock.Package,
	installed string,
) (bool, error) {
	data, err := fetch.Download(ctx, client, strings.TrimPrefix(row.SHA256, "sha256:"))
	if errors.Is(err, fetch.ErrVerify) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("download: %w", err)
	}

	return sameSource(installed, data) != nil, nil
}

func sameSource(installed string, data []byte) error {
	var tree bytes.Buffer

	err := archive.Write(&tree, os.DirFS(installed))
	if err != nil {
		return differ()
	}

	have, err := archive.SourceHash(tree.Bytes())
	if err != nil {
		return differ()
	}

	want, err := archive.SourceHash(data)
	if err != nil || have != want {
		return differ()
	}

	return nil
}

func differ() error {
	return fetch.Fail( //nolint:wrapcheck // worded by fetch
		fetch.ErrVerify, "installed files differ from the logged archive: run rtly fetch")
}

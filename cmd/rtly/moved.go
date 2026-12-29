package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/diff"
	"github.com/rattlery/rtly/internal/fetch"
)

// functionsIn lists what the libraries of the package in dir declare, or nil where one cannot be
// read, and then no path counts as moved.
func functionsIn(dir string) []string {
	libs, err := claims.Libraries(dir)
	if err != nil {
		return nil
	}

	var out []string

	for _, label := range libs {
		folder, name, _ := strings.Cut(strings.TrimPrefix(label, "//"), ":")

		found := core.Functions(filepath.Join(dir, filepath.FromSlash(folder)), name)
		if found == nil {
			return nil
		}

		out = append(out, found...)
	}

	return out
}

func functionsPacked(archive []byte) []string {
	work, err := os.MkdirTemp("", "rtly-moved-")
	if err != nil {
		return nil
	}

	defer os.RemoveAll(work) //nolint:errcheck // a leftover temp folder is harmless

	// Unpack leaves a folder that is already there as it is.
	into := filepath.Join(work, "pkg")

	err = fetch.Unpack(archive, into)
	if err != nil {
		return nil
	}

	return functionsIn(into)
}

func inFolder(dir string) func() []string {
	return func() []string { return functionsIn(dir) }
}

func inArchive(archive []byte) func() []string {
	return func() []string { return functionsPacked(archive) }
}

// dryWeaker is weakerThanEarlier for a folder that may not name its package yet.
func dryWeaker(ctx context.Context, deps env, name, version, dir string) func([]byte) []string {
	if name == "" {
		return func([]byte) []string { return nil }
	}

	read := weakerThanEarlier(ctx, deps, name, version)

	return func(claimed []byte) []string { return read(claimed, inFolder(dir)) }
}

// readFunctions downloads the newer version only where a path in it may have moved.
func readFunctions(
	ctx context.Context, client *fetch.Client, spec fetch.Spec, before, after *diff.Claims,
) {
	if !diff.MayMove(before, after) {
		return
	}

	got, err := client.Fetch(ctx, ".", spec.Full()+"@"+spec.Version)
	if err == nil {
		after.Functions = functionsPacked(got.Data)
	}
}

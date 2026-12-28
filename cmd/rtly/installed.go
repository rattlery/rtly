package main

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/verify"
)

const noBazel = "this folder has no MODULE.bazel to build them with. " +
	"rtly also wrote rtly.toml and rtly.lock here. " +
	"To use them, run rtly add in your Bazel project, or start one with rtly new <name>."

func packageCount(n int) string {
	if n == 1 {
		return "1 package"
	}

	return fmt.Sprintf("%d packages", n)
}

func printUseHint(deps env, res *fetch.Result) {
	owner, name := lock.SplitName(res.Name)
	dir := filepath.Join(".rtly", "pkgs", owner, name, res.Version)

	if !bazel.IsProject(".") {
		say.Printf(
			deps.stdout,
			"Next: the files are in %s, but %s\n", filepath.ToSlash(dir), noBazel,
		)

		return
	}

	reportLabel(deps.stdout, res, "", yourTarget)
}

// Removes an installed folder that differs from its logged archive, so fetch unpacks it again.
func dropChanged(ctx context.Context, deps env, dir string, pkg *lock.Package) (bool, error) {
	client, err := newFetch(deps)
	if err != nil {
		return false, err
	}

	owner, name := lock.SplitName(pkg.Name)
	folder := filepath.Join(dir, ".rtly", "pkgs", owner, name, pkg.Version)

	changed, err := verify.Changed(ctx, client, pkg, folder)
	if err != nil || !changed {
		return false, err //nolint:wrapcheck // worded by verify
	}

	err = pkgdir.Remove(dir, owner, name, pkg.Version)
	if err != nil {
		return false, fmt.Errorf("replace %s: %w", folder, err)
	}

	say.Printf(
		deps.stdout,
		"Replacing %s: its installed files differed from the logged archive.\n",
		filepath.ToSlash(folder),
	)

	return true, nil
}

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/verify"
)

func packageCount(n int) string {
	if n == 1 {
		return "1 package"
	}

	return fmt.Sprintf("%d packages", n)
}

func printUseHint(deps env, res *fetch.Result) {
	owner, name, _ := strings.Cut(res.Name, "/")
	dir := filepath.Join(".rtly", "pkgs", owner, name, res.Version)

	if !bazel.IsProject(".") {
		say.Printf(
			deps.stdout,
			"Next: the files are in %s, but this folder has no MODULE.bazel to build them with. "+
				"Make a project with rtly new <owner/name> and run rtly add %s in it.\n",
			filepath.ToSlash(dir), res.Name,
		)

		return
	}

	reportLabel(deps.stdout, res)
}

// Removes an installed folder that differs from its logged archive, so fetch unpacks it again.
func dropChanged(ctx context.Context, deps env, pkg *lock.Package, installed string) (bool, error) {
	client, err := newFetch(deps)
	if err != nil {
		return false, err
	}

	changed, err := verify.Changed(ctx, client, pkg, installed)
	if err != nil || !changed {
		return false, err //nolint:wrapcheck // worded by verify
	}

	err = os.RemoveAll(installed)
	if err != nil {
		return false, fmt.Errorf("replace %s: %w", installed, err)
	}

	say.Printf(
		deps.stdout,
		"Replacing %s: its installed files differed from the logged archive.\n",
		filepath.ToSlash(installed),
	)

	return true, nil
}

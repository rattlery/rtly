package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

type blockedError []error

func (b blockedError) Error() string {
	if len(b) == 1 {
		return b[0].Error()
	}

	return fmt.Sprintf("%d things stop the publish:%s", len(b), bullets(b))
}

func (b blockedError) Unwrap() []error { return b }

func bullets(items []error) string {
	var out strings.Builder

	for _, item := range items {
		fmt.Fprintf(&out, "\n  - %s", item.Error())
	}

	return out.String()
}

func warn(deps env, warnings []string) {
	for _, warning := range warnings {
		say.Printf(deps.stdout, "Warning: %s.\n", warning)
	}
}

func depWarnings(dir string) []string {
	raw, err := os.ReadFile(filepath.Join(dir, pack.ManifestFile)) //nolint:gosec // the project
	if err != nil {
		return nil
	}

	man, code := manifest.Parse(raw)
	if code != "" {
		return nil
	}

	names := make([]string, 0, len(man.Deps))
	for _, dep := range man.Deps {
		names = append(names, dep.Name)
	}

	var out []string

	for _, module := range bazel.Unlisted(dir, names) {
		out = append(out, "MODULE.bazel names "+module+
			", which rattlery.json does not list in deps, so users of your package will not get it: "+
			"rtly add it, then run rtly init")
	}

	return out
}

func readiness(deps env, dir string, opts *initman.Options) claims.Readiness {
	ready := claims.Check(dir)

	if deps.canPublish {
		ready.Blockers = append(ready.Blockers, programBlockers(dir)...)
	} else if !opts.CI {
		ready.Blockers = append(blockedError{platformBlocker()}, ready.Blockers...)
	}

	return ready
}

func programBlockers(dir string) []error {
	err := claims.MissingPrograms(dir, exec.LookPath)
	if err != nil {
		return []error{err}
	}

	return nil
}

// claimCount says how many claims go out, where that shows before the build.
func claimCount(dir string) string {
	count := claims.Count(dir)
	if count == 0 {
		return ""
	}

	return fmt.Sprintf("Claims: %d, proved by the build before the upload", count)
}

func withBlockers(deps env, err error, ready claims.Readiness) error {
	warn(deps, ready.Warnings)

	if len(ready.Blockers) > 0 {
		return append(blockedError{err}, ready.Blockers...)
	}

	return err
}

func printReadiness(deps env, dir string, ready claims.Readiness) {
	if len(ready.Blockers) == 0 {
		for _, line := range claims.Detect(dir) {
			say.Printf(deps.stdout, "  claims   %s\n", line)
		}
	}

	warn(deps, ready.Warnings)

	if len(ready.Blockers) > 0 {
		say.Printf(deps.stdout, "Before rtly publish works, fix:%s\n", bullets(ready.Blockers))
	}
}

func platformBlocker() error {
	return fmt.Errorf("%w: run it there, or publish from CI (rtly init --ci writes the file)",
		errUnsupported)
}

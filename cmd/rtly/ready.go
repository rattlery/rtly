package main

import (
	"fmt"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/initman"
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

func readiness(deps env, dir string, opts *initman.Options) claims.Readiness {
	ready := claims.Check(dir)
	if !deps.canPublish && !opts.CI {
		ready.Blockers = append(blockedError{platformBlocker()}, ready.Blockers...)
	}

	return ready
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

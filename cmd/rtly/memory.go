package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/login"
)

const (
	kbPerGB  = 1 << 20
	enoughGB = 16
	// A runner sold as 16 GB reports a little under 16 GiB, so these GB are decimal.
	enoughKB   = enoughGB * 1_000_000_000 / 1024
	memTotalKB = "MemTotal:"
)

// warnMemory says once, in CI, that this machine is too small to prove what is in dirs.
func warnMemory(ctx context.Context, deps env, dirs ...string) {
	if !login.InCI(os.Getenv) || !slices.ContainsFunc(dirs, func(dir string) bool {
		return claims.HasSource(dir) && claims.IsBazel(dir)
	}) {
		return
	}

	raw, err := os.ReadFile(thisMachine(ctx).meminfo)
	if err != nil {
		return
	}

	total := memTotal(string(raw))
	if total <= 0 || total >= enoughKB {
		return
	}

	host, way := "GitHub", ", or a public repository"
	if os.Getenv("GITHUB_ACTIONS") == "" {
		host, way = "GitLab", ""
	}

	warn(deps, []string{fmt.Sprintf("This machine has %.1f GB of memory and proving the standard "+
		"library needs about %d GB, so %s may cut the job off. Use a runner with %d GB%s",
		float64(total)/kbPerGB, enoughGB, host, enoughGB, way)})
}

// gatherToPublish leaves the memory warning to publish --all, which says it once.
func gatherToPublish(ctx context.Context, deps env, dir string) (claims.Report, error) {
	if shownOf(ctx) == "" {
		warnMemory(ctx, deps, dir)
	}

	return claims.Gather(ctx, dir) //nolint:wrapcheck // worded already
}

// memTotal is zero where meminfo does not say.
func memTotal(meminfo string) int {
	for line := range strings.Lines(meminfo) {
		fields := strings.Fields(line)
		if len(fields) > 1 && fields[0] == memTotalKB {
			kb, _ := strconv.Atoi(fields[1]) //nolint:errcheck // zero says unknown

			return kb
		}
	}

	return 0
}

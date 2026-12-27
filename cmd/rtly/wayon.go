package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

var (
	outsideDep = regexp.MustCompile(
		`depends on "@@?([A-Za-z0-9_.-]+)[^"]*", which is outside the archive`,
	)
	macroCall = regexp.MustCompile(
		`no rattle_library to claim: .*"([^"]+)" line [0-9]+: the call of "([^"]+)" holds more than plain`,
	)
	gitOverride = regexp.MustCompile(`git_override\([^)]*\)`)
	moduleNamed = regexp.MustCompile(`module_name\s*=\s*"([^"]+)"`)
	githubRepo  = regexp.MustCompile(
		`remote\s*=\s*"https://github\.com/([^/"]+)/([^/"]+?)(?:\.git)?/?"`,
	)
)

const stillPublishes = "the package still publishes. "

// waysOn says what to do about libraries that will go out without claimed proofs.
func waysOn(ctx context.Context, deps env, dir string, warnings []string) []string {
	var out []string

	var outside []string

	for _, warning := range warnings {
		if found := macroCall.FindStringSubmatch(warning); found != nil {
			out = append(out, fmt.Sprintf(
				stillPublishes+"For claimed proofs, move the %q call out of %q",
				found[2],
				found[1],
			))
		}

		found := outsideDep.FindStringSubmatch(warning)
		if len(found) > 0 && !strings.HasPrefix(found[1], "rtly_") {
			outside = append(outside, found[1])
		}
	}

	if len(outside) > 0 {
		out = append(out, stillPublishes+allOnTheHub(ctx, deps, dir, outside))
	}

	return out
}

// hubLimit is what the hub's checker cannot take from a package that still publishes.
type hubLimit struct {
	said []string
	// refused names the libraries left unclaimed, whose contracts are not the author's to keep.
	refused []string
}

func limitOf(dir string, warnings []string) *hubLimit {
	var said []string

	for _, warning := range warnings {
		if outsideDep.MatchString(warning) || strings.Contains(warning, claims.Unsupported) ||
			strings.Contains(warning, "which the hub does not take") {
			said = append(said, warning)
		}
	}

	if len(said) == 0 {
		return nil
	}

	return &hubLimit{said: said, refused: claims.NotClaimed(dir)}
}

func (l *hubLimit) libraries() []string {
	if l == nil {
		return nil
	}

	return l.refused
}

func (l *hubLimit) with(warnings []string) []string {
	if l == nil {
		return warnings
	}

	return slices.Concat(l.said, warnings)
}

// annotate puts the warnings on the GitHub run page, past the filter that drops workflow commands.
func (r *release) annotate(deps env) {
	if r.limit == nil || !r.inCI || os.Getenv("GITHUB_ACTIONS") == "" || deps.replying() {
		return
	}

	out := say.Raw(deps.stdout)

	for _, warning := range r.limit.said {
		line := "::warning::" + strings.ReplaceAll(oneLine(warning), "%", "%25") + "\n"
		_, _ = io.WriteString(out, line) //nolint:errcheck // a log line
	}
}

// core names only the first such dependency of a library, so the BUILD files give the rest.
func allOnTheHub(ctx context.Context, deps env, dir string, named []string) string {
	modules := slices.Concat(named, claims.OutsideRepos(dir))
	slices.Sort(modules)
	modules = slices.Compact(modules)

	lines := make([]string, len(modules))
	for idx, module := range modules {
		lines[idx] = onTheHub(ctx, deps, dir, module)
	}

	if len(lines) == 1 {
		return lines[0]
	}

	return "Dependencies from another registry:\n  " + strings.Join(lines, "\n  ")
}

func onTheHub(ctx context.Context, deps env, dir, module string) string {
	name := strings.ToLower(strings.ReplaceAll(module, "_", "-"))

	client, err := newFetch(deps)
	if err == nil {
		if full := hubName(ctx, client, dir, module, name); full != "" {
			return fmt.Sprintf("%s is on Rattlery as %s: rtly add %s", module, full, full)
		}
	}

	return fmt.Sprintf(
		"See whether %s is on Rattlery with rtly search %s, then rtly add it",
		module,
		name,
	)
}

// hubName is the package that the module's git_override points at, or the only one of its name.
func hubName(ctx context.Context, client *fetch.Client, dir, module, name string) string {
	if full := overridden(dir, module); full != "" {
		_, err := client.Package(ctx, full)
		if err == nil {
			return full
		}
	}

	body, err := client.Search(ctx, name, 1)
	if err != nil {
		return ""
	}

	var reply hubRows

	err = json.Unmarshal(body, &reply)
	if err != nil {
		return ""
	}

	var same []string

	for i := range reply.Packages {
		row := &reply.Packages[i]
		if row.Name == name && isFullName(row.Owner+"/"+row.Name) {
			same = append(same, row.Owner+"/"+row.Name)
		}
	}

	if len(same) != 1 {
		return ""
	}

	return same[0]
}

func overridden(dir, module string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "MODULE.bazel")) //nolint:gosec // the project
	if err != nil {
		return ""
	}

	for _, block := range gitOverride.FindAllString(string(raw), -1) {
		named := moduleNamed.FindStringSubmatch(block)
		repo := githubRepo.FindStringSubmatch(block)

		if len(named) > 0 && named[1] == module && len(repo) > 0 {
			return lock.ShortHost + strings.ToLower(repo[1]+"/"+repo[2])
		}
	}

	return ""
}

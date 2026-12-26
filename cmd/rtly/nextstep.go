package main

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

func fixFirst(dir string) string {
	return "deal with what is named above, then run rtly publish --dry-run" + trailingFolder(dir)
}

// moduleFirst drops every other blocker where MODULE.bazel is missing, since no step works
// without it.
func moduleFirst(blockers []error) []error {
	missing := slices.DeleteFunc(slices.Clone(blockers), func(blocker error) bool {
		return !errors.Is(blocker, claims.ErrNoModule)
	})
	if len(missing) == 0 {
		return blockers
	}

	return missing
}

type project struct {
	dir, name, version string
	// written tells that the CI file is there, stated that this run was given the version.
	written, stated bool
}

// step is what gets a version published from CI. why is empty where nothing is in the way,
// and tag where no tag is left to push under this version.
type step struct {
	why, do, tag        string
	held, lacksWorkflow bool
}

// nextStep is the one answer that init, the dry run and publish give.
func nextStep(ctx context.Context, deps env, proj project) step {
	out := step{why: "", do: "", tag: "", held: false, lacksWorkflow: false}
	out.held = askReleased(
		ctx,
		deps,
		lock.Moved(strings.ToLower(proj.name)),
		proj.version,
	).SHA256 != ""
	prefix := initman.TagPrefix(proj.dir)

	for _, tag := range []string{prefix + "v" + proj.version, prefix + proj.version} {
		_, err := pack.Git(ctx, proj.dir, "rev-parse", "-q", "--verify", "refs/tags/"+tag)
		if err != nil {
			continue
		}

		out.why = "the tag " + tag + " already exists"
		if tagWithoutCI(ctx, proj.dir, tag) {
			out.lacksWorkflow = true
			out.why += " without the workflow, so it publishes nothing. Leave it where it is"
		}

		break
	}

	if out.why == "" && out.held {
		out.why = "the hub already holds " + proj.version
	}

	switch {
	case out.why != "" && proj.written:
		out.do = "run " + bumpIn(proj.dir) + ", commit, then push the tag it prints"
	case out.why != "":
		out.do = "run " + bumpIn(proj.dir) + ", then " + initCIIn(proj.dir)
	default:
		unbumped(ctx, proj, &out)
	}

	return out
}

// unbumped is the step for a version that neither a tag nor the hub has.
func unbumped(ctx context.Context, proj project, out *step) {
	ahead := ""
	if !proj.stated {
		ahead = initman.TagAhead(ctx, proj.dir, proj.version)
	}

	switch {
	case ahead != "":
		out.why = "the newest tag is " + ahead
		out.do = "run rtly init --ci --version <the next version>" + trailingFolder(proj.dir) +
			", commit, then push the tag it prints"
	case !proj.written:
		out.do = "run " + initCIIn(proj.dir)
	default:
		out.tag = initman.TagPrefix(proj.dir) + "v" + proj.version
		out.do = "commit, then push the tag " + out.tag
	}
}

func initCIIn(dir string) string { return "rtly init --ci" + trailingFolder(dir) }

func trailingFolder(dir string) string {
	if dir == "." {
		return ""
	}

	return " " + dir
}

// stopsCI tells whether a push of the tag could not end in a package that works.
func stopsCI(dir string) bool {
	ready := claims.Check(dir)

	return slices.ContainsFunc(ready.Blockers, func(blocker error) bool {
		return !noToolchain(blocker)
	}) || slices.ContainsFunc(ready.Warnings, func(warning string) bool {
		return strings.Contains(warning, claims.Unbuildable)
	})
}

// sayNext says the next step once the CI file is written.
func sayNext(ctx context.Context, deps env, proj project) {
	if stopsCI(proj.dir) {
		say.Printf(deps.stdout, "Next: %s.\n", fixFirst(proj.dir))

		return
	}

	next := nextStep(ctx, deps, proj)

	switch {
	case next.tag != "":
		say.Printf(
			deps.stdout,
			"Next: commit rattlery.json and the workflow, then tag that commit "+
				"and push the tag %s to publish.\n",
			next.tag,
		)

		return
	default:
		say.Printf(deps.stdout, "Next: commit rattlery.json and the workflow. %s: %s.",
			strings.ToUpper(next.why[:1])+next.why[1:], next.do)
	}

	if next.lacksWorkflow && !next.held {
		say.Printf(deps.stdout, " Or publish %s as a first release from your own "+
			"x86-64 Linux machine with rtly publish.", proj.version)
	}

	say.Printf(deps.stdout, "\n")
}

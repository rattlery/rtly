package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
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
	// written tells that the CI file is there.
	written bool
}

// step is what gets a version published from CI. why is empty where nothing is in the way,
// and tag where no tag is left to make under this version. tagged means only the push is left.
type step struct {
	why, do, tag                string
	held, lacksWorkflow, tagged bool
}

func (s step) told() string {
	if s.why == "" {
		return s.do
	}

	return s.why + ". Next, " + s.do
}

// nextStep is the one answer that init, the dry run and publish give.
func nextStep(ctx context.Context, deps env, proj project) step {
	out := step{why: "", do: "", tag: "", held: false, lacksWorkflow: false, tagged: false}
	out.held = askReleased(
		ctx,
		deps,
		lock.Moved(strings.ToLower(proj.name)),
		proj.version,
	).SHA256 != ""
	prefix := initman.ReleasePrefix(proj.dir)

	if tag := localTag(ctx, proj.dir, prefix+"v"+proj.version, prefix+proj.version); tag != "" {
		onTag(ctx, proj.dir, tag, &out)
	}

	if out.tagged {
		return out
	}

	if out.why == "" && out.held {
		out.why = "the hub already holds " + proj.version
	}

	switch {
	case out.why != "" && proj.written:
		out.do = "run " + bumpFree(ctx, proj) + ", commit, then push the tag it prints"
	case out.why != "":
		out.do = "run " + bumpFree(ctx, proj) + ", then " + initCIIn(proj.dir)
	default:
		unbumped(ctx, proj, &out)
	}

	return out
}

// onTag is what a tag that already exists means for the version.
func onTag(ctx context.Context, dir, tag string, out *step) {
	out.why = "the tag " + tag + " already exists"
	out.lacksWorkflow = tagWithoutCI(ctx, dir, tag)

	switch {
	case out.lacksWorkflow:
		out.why += " without the workflow, so it publishes nothing. Leave it where it is"
	case !out.held && tagIsHere(ctx, dir, tag):
		out.why, out.tagged = "", true
		out.do = "git push origin " + tag + ", or if the tag is there already, run its CI job again"
	default:
		out.tagged = false
	}
}

// localTag is the first of the tags that the repository has, or empty.
func localTag(ctx context.Context, dir string, tags ...string) string {
	for _, tag := range tags {
		_, err := pack.Git(ctx, dir, "rev-parse", "-q", "--verify", "refs/tags/"+tag)
		if err == nil {
			return tag
		}
	}

	return ""
}

// tagIsHere tells whether the tag is on the current commit and holds the version files as they are.
func tagIsHere(ctx context.Context, dir, tag string) bool {
	head, err := pack.Git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return false
	}

	commit, err := pack.Git(ctx, dir, "rev-parse", "refs/tags/"+tag+"^{commit}")
	if err != nil || !bytes.Equal(head, commit) {
		return false
	}

	return !slices.ContainsFunc([]string{pack.ManifestFile, moduleFile}, func(name string) bool {
		here, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // the project's own file
		if err != nil {
			here = nil
		}
		// cat-file runs none of the filters a crafted git config could name.
		tagged, err := pack.Git(ctx, dir, "cat-file", "blob", tag+":./"+name)
		if err != nil {
			tagged = nil
		}

		return !bytes.Equal(unixLines(here), unixLines(tagged))
	})
}

func unixLines(text []byte) []byte { return bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n")) }

// unbumped is the step for a version that neither a tag nor the hub has.
func unbumped(ctx context.Context, proj project, out *step) {
	ahead := initman.TagAhead(ctx, proj.dir, proj.version)

	switch {
	case ahead != "":
		out.why = "the newest tag is " + ahead
		out.do = "run rtly init --ci --version " +
			initman.FreeVersion(ctx, proj.dir, proj.version) + trailingFolder(proj.dir) +
			", commit, then push the tag it prints"
	case !proj.written:
		out.do = "run " + initCIIn(proj.dir)
	default:
		out.tag = initman.ReleasePrefix(proj.dir) + "v" + proj.version
		out.do = "commit, then push the tag " + out.tag
	}
}

func bumpFree(ctx context.Context, proj project) string {
	free := initman.FreeVersion(ctx, proj.dir, proj.version)

	switch free {
	case "":
		return bumpIn(proj.dir)
	case initman.NextPatch(proj.version):
		return bumpIn(proj.dir) + " (to " + free + ")"
	default:
		return strings.Replace(bumpIn(proj.dir), bumpPatch, free, 1)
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
func stopsCI(ctx context.Context, dir string) bool {
	ready := claims.Check(dir)

	return len(localDepWarnings(ctx, dir)) > 0 ||
		slices.ContainsFunc(ready.Blockers, func(blocker error) bool {
			return !noToolchain(blocker)
		}) ||
		slices.ContainsFunc(ready.Warnings, func(warning string) bool {
			return strings.Contains(warning, claims.Unbuildable)
		})
}

// sayNext says the next step once the CI file is written.
func sayNext(ctx context.Context, deps env, proj project) {
	if stopsCI(ctx, proj.dir) {
		say.Printf(deps.stdout, "Next: %s.\n", fixFirst(proj.dir))

		return
	}

	next := nextStep(ctx, deps, proj)

	switch {
	case next.tagged:
		say.Printf(deps.stdout, "Next: %s.\n", next.do)

		return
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

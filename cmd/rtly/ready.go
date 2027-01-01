package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/swap"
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
		if reply, ok := deps.stdout.(answerWriter); ok {
			fmt.Fprintf(reply.answer.said, "Warning: %s.\n", warning)
		}

		say.Printf(deps.stdout, "Warning: %s.\n", warning)
	}
}

func offGitLab(name string) []string {
	if !initman.OnGitLab(name) || os.Getenv("GITLAB_CI") == "true" {
		return nil
	}

	return []string{
		"the hub takes a gitlab.com name only from a GitLab CI job of its own project: " +
			"rtly init --ci writes that job",
	}
}

// fetchDeps installs what rtly.lock names and a fresh checkout lacks, so no second step is needed.
func fetchDeps(ctx context.Context, deps env, dir string) {
	file, err := lock.Read(dir)
	if err != nil {
		return
	}

	for _, pkg := range file.Packages {
		if !pkg.Direct {
			continue
		}

		_, err = os.Stat(pack.InstalledManifest(dir, &pkg))
		if err == nil && !tampered(ctx, deps, dir, &pkg) {
			continue
		}

		client, fetchErr := newFetch(deps)
		if fetchErr == nil {
			_, fetchErr = client.AddTree(ctx, dir, pkg.Name+"@"+pkg.Version, true)
		}

		if fetchErr != nil {
			warn(deps, []string{"could not fetch " + pkg.Name + "@" + pkg.Version + ": " +
				strings.TrimSuffix(fetchErr.Error(), ".")})
		}
	}
}

// tampered drops an installed dependency that differs from its logged archive.
func tampered(ctx context.Context, deps env, dir string, pkg *lock.Package) bool {
	changed, err := dropChanged(ctx, deps, dir, pkg)
	if err != nil {
		warn(deps, []string{"could not check the files of " + pkg.Name + "@" + pkg.Version + ": " +
			strings.TrimSuffix(err.Error(), ".")})
	}

	return changed
}

// projectWarnings names what rtly passes over or treats differently in the project folder.
func projectWarnings(dir string) []string {
	var out []string

	if pkgdir.Linked(filepath.Join(dir, ".rtly")) {
		out = append(
			out,
			".rtly is a link, so rtly writes and deletes package files where it points",
		)
	} else if pkgdir.Linked(filepath.Join(dir, packagesDir)) {
		out = append(
			out,
			".rtly/pkgs is a link, so rtly writes and deletes package files where it points",
		)
	}

	out = append(out, config.Unknown(dir)...)

	for _, row := range lock.Ignored(dir) {
		out = append(out, "rtly.lock row "+strconv.Quote(row)+
			" is not a package name and version, so it is ignored")
	}

	return out
}

func leftOutWarnings(dir string) []string {
	left := pack.LeftOut(dir)
	out := make([]string, 0, len(left))

	for _, dep := range left {
		out = append(out, dep+" is not installed and "+pack.ManifestFile+
			" does not state it, so it is left out of the dependencies")
	}

	return out
}

// localDepWarnings is for a sibling that is built from its folder here and that no user gets,
// since rattlery.json does not state it.
func localDepWarnings(ctx context.Context, dir string) []string {
	run := siblingsOf(ctx)
	local := bazel.LocalDeps(dir)
	out := make([]string, 0, len(local))
	man, _ := statedManifest(dir)

	for _, dep := range local {
		name := "that package"
		add := "it"
		published := false

		if stated := folderName(folderOf(dir, dep.Folder)); stated != "" {
			if slices.ContainsFunc(man.Deps, func(one manifest.Dep) bool {
				return lock.Moved(one.Name) == stated
			}) {
				continue
			}

			name, add = stated, stated
			published = run.published[stated]
		}

		advice := "run rtly add " + add + " here and use the label it prints"
		asIs := []manifest.Dep{{Name: add, Version: "", Manifest: ""}}

		switch {
		case dep.Included:
			advice = "move the bazel_dep and local_path_override of " + dep.Module +
				" from the included file into MODULE.bazel, then run rtly publish --all"
		// Under the same repository name, publish --all states it by itself.
		case bazel.RepoNames(dir, asIs)[dep.Repo] == add:
			advice = "rtly publish states it once " + name + " is on the hub, " +
				"or publish both at once with rtly publish --all"
			if run.all {
				advice = "rtly publish --all states it once " + name + " can be published"
			}
		case published:
		case run.all:
			advice = "once " + name + " is published, " + advice
		default:
			advice = "publish " + name + " first, then " + advice
		}

		out = append(out, "MODULE.bazel takes "+dep.Module+
			" from a folder with local_path_override, which is not published as a dependency, "+
			"so users of your package cannot build it: "+advice)
	}

	return out
}

// linkWarnings says where a write to each name goes when a link takes it out of dir.
func linkWarnings(dir string, names ...string) []string {
	var out []string

	for _, name := range names {
		if target, left := pkgdir.Outside(dir, name); left {
			out = append(out, filepath.ToSlash(name)+
				" is a link that leaves the project, so rtly writes to "+target)
		}
	}

	return out
}

// written names what a command writes in the project folder through any link there.
func written(args []string) []string {
	switch {
	case !writes(args):
		return nil
	case args[0] == cmdVendor:
		return []string{fetch.VendorPath}
	case args[0] == cmdToolchain:
		return []string{config.FileName}
	default:
		return []string{moduleFile, config.FileName}
	}
}

func writes(args []string) bool {
	has := func(flag string) bool { return slices.Contains(args[1:], flag) }

	switch args[0] {
	case cmdRemove, cmdVendor:
		return true
	case cmdAdd, cmdUpdate:
		return !has(flagDryRun)
	case cmdLock:
		return !has(flagCheck)
	case cmdAudit, cmdTidy:
		return has(flagFix) && !has(flagDryRun)
	case cmdToolchain:
		return len(args) > 1 && args[1] == wordPin
	default:
		return false
	}
}

// otherBuild says where Bazel may build another version than the one the claims rest on.
func otherBuild(dir string) []string {
	const rest = ": Bazel may build something else than the claims rest on"

	var out []string

	for _, override := range bazel.Overrides(dir, lock.File{Packages: nil}) {
		out = append(out, "MODULE.bazel has a "+override+rest)
	}

	file, err := lock.Read(dir)
	if err != nil {
		return out
	}

	err = bazel.Check(dir, file)
	if err != nil {
		out = append(out, err.Error()+rest)
	}

	return out
}

func depWarnings(ctx context.Context, listing *pack.Listing) []string {
	dir := listing.Dir
	listed := pack.DepNames(dir)
	dev := pack.DevNames(dir)
	out := append(projectWarnings(dir), otherBuild(dir)...)

	out = append(out, devOnlyWarnings(dir)...)
	out = append(out, localDepWarnings(ctx, dir)...)

	_, err := lock.Read(dir)
	if err != nil {
		out = append(out, err.Error()+", so no dependency is taken from it")
	}

	for _, module := range bazel.Unlisted(listing, slices.AppendSeq(slices.Clone(listed), maps.Keys(dev))) {
		out = append(out, "the project names "+module+
			", which is not a dependency of this package, so users of your package will not get it: "+
			"run rtly add "+bazel.PackageName(module))
	}

	cfg, err := config.Load(dir)
	if err != nil {
		return out
	}

	for _, name := range cfg.Dependencies {
		if !slices.Contains(listed, name) && !dev[name] {
			out = append(out, "rtly.toml lists "+name+
				", which rtly.lock does not hold, so it is not published: run rtly lock")
		}
	}

	return out
}

func readiness(
	ctx context.Context, deps env, dir string, opts *initman.Options,
) claims.Readiness {
	listing := pack.NewListing(dir)
	ready := claims.CheckListed(listing)

	switch {
	case opts.CI:
	case deps.canPublish:
		ready.Blockers = append(ready.Blockers, programBlockers(listing)...)
	default:
		ready.Blockers = append(blockedError{platformBlocker(ctx, deps, dir)}, ready.Blockers...)
	}

	return ready
}

func programBlockers(listing *pack.Listing) []error {
	err := claims.MissingProgramsListed(listing, exec.LookPath)
	if err != nil {
		return []error{err}
	}

	return nil
}

// brokenManifest is the error for a rattlery.json that is not JSON at all.
func brokenManifest(dir string) error {
	raw, err := pack.ReadManifest(dir)
	if errors.Is(err, swap.ErrUTF16) {
		return err //nolint:wrapcheck // names the file
	}

	if err == nil && !json.Valid(raw) {
		return pack.Refused(manifest.CodeNotCanonical, raw) //nolint:wrapcheck // worded by pack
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
	if len(ready.Blockers) == 0 && len(claims.AbsentPackages(dir)) == 0 {
		for _, line := range claims.Detect(dir) {
			say.Printf(deps.stdout, "  claims   %s\n", line)
		}
	}

	warn(deps, ready.Warnings)

	if len(ready.Blockers) > 0 {
		say.Printf(deps.stdout, "Before rtly publish works, fix:%s\n", bullets(ready.Blockers))
	}
}

// ciReadyError is errUnsupported where the pipeline that publishes is already written.
type ciReadyError struct{ next func() step }

func (ciReadyError) Error() string { return errUnsupported.Error() + ", and CI publishes this" }

func (ciReadyError) Unwrap() error { return errUnsupported }

func platformBlocker(ctx context.Context, deps env, dir string) error {
	tag := initman.CITag(dir)
	if tag == "" {
		return fmt.Errorf("%w: run it there, or publish from CI (rtly init --ci writes the file)",
			errUnsupported)
	}

	return ciReadyError{next: func() step {
		if stopsCI(ctx, dir) {
			return step{
				why:           "",
				do:            fixFirst(dir),
				tag:           "",
				held:          false,
				lacksWorkflow: false,
				tagged:        false,
			}
		}

		man, _ := statedManifest(dir)

		return nextStep(ctx, deps, project{
			dir: dir, name: man.Name, version: strings.TrimPrefix(tag, initman.TagPrefix(dir)+"v"),
			written: true,
		})
	}}
}

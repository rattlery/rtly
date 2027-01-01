package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

// dryRun shows what a publish would upload. It needs no login or toolchain and sends nothing.
func dryRun(ctx context.Context, deps env, opts *publishOpts) error {
	deps.put("dry_run", true)

	if opts.bundle != nil {
		return dryRunArchive(ctx, deps, opts)
	}

	problems := dryShow(ctx, deps, opts)

	blocked := errors.As(problems, new(blockedError)) && brokenManifest(opts.dir) == nil
	if problems == nil || blocked {
		say.Printf(deps.stdout, "Dry run: nothing was sent.\n")
	}

	return problems
}

// dryShow says what one package's publish would upload, and returns what would stop it.
func dryShow(ctx context.Context, deps env, opts *publishOpts) error {
	err := needFolder(opts.dir)
	if err != nil {
		return err
	}

	var problems blockedError

	fetchDepsAlone(ctx, deps, cmdPublish, opts.dir)

	err = stateAndWarn(ctx, deps, opts.dir)
	if err != nil {
		return err
	}

	var placeholders []string

	listing := pack.NewListing(opts.dir)
	packed, err := listing.Pack()
	unstated := errors.Is(err, pack.ErrNoManifest)

	asReleased(ctx, deps, opts.dir, &packed)

	if unstated {
		sayAll(ctx, deps, opts.dir)

		problems = append(problems,
			fmt.Errorf("%w (looked in %s): run %s", err, opts.dir, initIn(opts.dir)))
	} else if err != nil {
		problems = append(problems, fmt.Errorf("%w (looked in %s)", err, opts.dir))
	}

	if brokenManifest(opts.dir) != nil {
		return problems
	}

	files := packed.Files
	if err != nil {
		// The same fault may stop the list too, and it is already a problem.
		files, _ = listing.Sources() //nolint:errcheck // said above
	} else {
		placeholders = append(placeholders, sayPacked(deps, &packed)...)
		placeholders = append(placeholders, dryVersionNotes(ctx, deps, opts.dir, &packed)...)
		placeholders = append(placeholders, confirmNotes(opts.confirm, &packed)...)
	}

	// Without rattlery.json there is no package, so no list of what would go out.
	if !unstated {
		placeholders = append(placeholders, sayFiles(ctx, deps, listing, files)...)
	}

	weaker := dryWeaker(ctx, deps, packed.Name, packed.Version, opts.dir)
	problems = append(problems, dryRunFindings(ctx, deps, listing, placeholders, weaker)...)
	sayFork(deps, opts.dir, nil)

	if len(problems) > 0 {
		return blockedError(moduleFirst(problems))
	}

	return nil
}

// unready is what the publish steps need and the folder lacks, though the dry run passes.
func unready(ctx context.Context, dir string, files []pack.File) []string {
	var found []string

	// Below the repository root, pack.Notes says why no licence file is taken.
	if pack.Place(dir).Sub == "" && !pack.HasOwnLicence(dir, files) {
		found = append(found, "there is no LICENSE file, so the package would ship "+
			"without the licence text: add one before you publish")
	}

	if initman.Repository(ctx, dir) == "" {
		found = append(found, "there is no origin remote on github.com or gitlab.com, "+
			"which publishing from CI needs: run git remote add origin YOUR-REPOSITORY-URL")
	}

	return found
}

func sayAll(ctx context.Context, deps env, dir string) {
	folders, err := sourceFolders(ctx, dir)
	if err == nil && len(folders) > 1 {
		say.Printf(deps.stdout, "This folder holds %s: run rtly publish --all --dry-run.\n",
			packageCount(len(folders)))
	}
}

func sayFiles(ctx context.Context, deps env, listing *pack.Listing, files []pack.File) []string {
	dir := listing.Dir

	listFiles(deps, files)

	found := append(pack.HomePaths(dir, files), bundleWarnings(dir, files)...)
	if !slices.ContainsFunc(claims.CheckListed(listing).Blockers, claims.OwnLineGone) {
		found = append(found, overrideNotes(dir)...)
	}

	sayClaimCount(deps, dir)

	return append(found, unready(ctx, dir, files)...)
}

func confirmNotes(confirmed string, packed *pack.Result) []string {
	if confirmedIfPacked(confirmed, packed) == nil {
		return nil
	}

	return []string{otherConfirm(confirmed, packed.Name+"@"+packed.Version)}
}

func otherConfirm(confirmed, packed string) string {
	return flagConfirm + " " + confirmed + " is not " + packed +
		", so a publish with it would upload nothing"
}

func bundleWarnings(root string, files []pack.File) []string {
	held := map[string]bool{}
	for _, file := range files {
		held[file.Path] = true
	}

	var out []string

	for _, file := range files {
		folder := path.Dir(file.Path)
		claimed := path.Join(folder, initman.ClaimsFile)

		if path.Base(file.Path) != initman.ArchiveFile || !held[claimed] {
			continue
		}

		names := []string{file.Path, claimed}

		for _, other := range files {
			if path.Dir(other.Path) == folder && path.Ext(other.Path) == ".sig" &&
				initman.IsBundleFile(root, other.Path) {
				names = append(names, other.Path)
			}
		}

		last := len(names) - 1
		out = append(out, strings.Join(names[:last], ", ")+" and "+names[last]+
			" look like a packed bundle, and are published as part of the package: "+
			"if you did not mean that, move them out of the package folder")
	}

	return out
}

// sayPacked says what goes out, and returns what rtly new left to fill in.
func sayPacked(deps env, packed *pack.Result) []string {
	deps.put(keyName, packed.Name)
	deps.put(cmdVersion, packed.Version)
	say.Printf(
		deps.stdout,
		"%s %s\nDescription: %s\n",
		packed.Name,
		packed.Version,
		packed.Description,
	)
	sayDeps(deps.stdout, packed.Deps)

	found := append(offGitLab(packed.Name), packed.Warnings...)

	if packed.Description == newDescription {
		found = append(found, fmt.Sprintf(
			"the description %q is the placeholder rtly new wrote: change it in %s",
			newDescription, pack.ManifestFile))
	}

	return found
}

// What this machine lacks does not stop a publish from CI.
//
//nolint:nonamedreturns // gocritic and revive ask for names
func sortBlockers(
	ctx context.Context, deps env, listing *pack.Listing, blockers []error,
) (local, problems []error) {
	if !deps.canPublish {
		local = append(local, platformBlocker(ctx, deps, listing.Dir))
	} else {
		local = append(local, programBlockers(listing)...)
	}

	for _, blocker := range blockers {
		if !noToolchain(blocker) {
			problems = append(problems, blocker)
		} else if deps.canPublish {
			local = append(local, blocker)
		}
	}

	if slices.ContainsFunc(problems, func(problem error) bool {
		return errors.Is(problem, claims.ErrNoModule)
	}) {
		local = nil
	}

	return local, problems
}

// dryRunFindings says the warnings and returns what would stop the publish.
func dryRunFindings(
	ctx context.Context, deps env, listing *pack.Listing, found []string,
	weaker func([]byte) []string,
) []error {
	dir := listing.Dir
	ready := claims.CheckListed(listing)
	warnings := slices.Concat(found, listing.Notes(), ready.Warnings)
	warnings = append(warnings, waysOn(ctx, deps, dir, ready.Warnings)...)
	warnings = append(warnings, depWarnings(ctx, listing)...)
	warnings = append(warnings, leftOutWarnings(dir)...)
	warnings = append(warnings, initman.OldCI(dir)...)
	warnings = append(warnings, initman.OldTagCheck(dir)...)
	warnings = append(warnings, ready.Weak...)

	if planned := claims.SourceClaims(dir); planned != nil {
		warnings = append(warnings, weaker(planned)...)
	}

	local, problems := sortBlockers(ctx, deps, listing, ready.Blockers)

	for _, lack := range local {
		text := strings.TrimSuffix(lack.Error(), ".")

		if written, ok := errors.AsType[ciReadyError](lack); ok && len(problems) == 0 {
			next := written.next()
			if !slices.ContainsFunc(
				warnings,
				func(one string) bool { return strings.Contains(one, next.do) },
			) {
				text += ": " + next.told()
			}
		}

		warnings = append(warnings, text)
	}

	warn(deps, warnings)
	deps.put(warningsKey, warnings)

	return problems
}

func dryRunArchive(ctx context.Context, deps env, opts *publishOpts) error {
	rel, err := loadRelease(opts.bundle, false)
	if err != nil {
		return err
	}

	files, private, err := archiveFiles(rel.archive)
	if err != nil {
		return err
	}

	deps.put(keyName, rel.name)
	deps.put(cmdVersion, rel.version)
	say.Printf(deps.stdout, "%s %s\n", rel.name, rel.version)
	listFiles(deps, files)

	if opts.bundle.folder != "" {
		sayFolder(deps, archiveFolder(ctx, deps, opts, rel.name))
	}

	sayProvedParts(deps, rel.claims)
	warn(deps, weakerThanEarlier(ctx, deps, rel.name, rel.version)(
		rel.claims, inArchive(rel.archive)))

	if checkConfirmed(opts.confirm, rel.name, rel.version) != nil {
		private = append(private, otherConfirm(opts.confirm, rel.name+"@"+rel.version))
	}

	warn(deps, private)

	if warning := claims.ClaimsWarning(rel.claims); warning != "" {
		warn(deps, []string{warning})
		private = append(private, warning)
	}

	if len(private) > 0 {
		deps.put("warnings", private)
	}

	say.Printf(deps.stdout, "Dry run: nothing was sent.\n")

	return nil
}

func sayDeps(out io.Writer, deps []manifest.Dep) {
	for _, dep := range deps {
		say.Printf(out, "Depends on %s %s or newer\n", dep.Name, dep.Version)
	}
}

func listFiles(deps env, files []pack.File) {
	var total int64

	rows := make([]map[string]any, 0, len(files))

	for _, file := range files {
		total += file.Size
		rows = append(rows, map[string]any{"path": file.Path, "size": file.Size})
		say.Printf(deps.stdout, "%10d  %s\n", file.Size, file.Path)
	}

	deps.put("files", rows)
	deps.put("bytes", total)
	say.Printf(deps.stdout, "%s, %d bytes before compression\n", fileCount(len(files)), total)
}

func sayClaimCount(deps env, dir string) {
	deps.put("built", false)
	deps.put("proved", false)

	count := claims.Count(dir)
	if count == 0 && claims.NoneToCome(dir) {
		say.Printf(deps.stdout, "Claims: none, this version claims no proofs\n")

		return
	}

	stated := "known only after the build"

	if count > 0 {
		deps.put("claims", count)

		stated = fmt.Sprintf("%d stated in the source", count)
	}

	note := "This dry run did not build or prove anything. " + howToProve(deps, dir)
	deps.put("claims_note", note)
	say.Printf(deps.stdout, "Claims: %s\n%s\n", stated, note)
}

func howToProve(deps env, dir string) string {
	if !deps.canPublish && initman.CITag(dir) != "" {
		return "CI builds and proves them when it publishes."
	}

	if !deps.canPublish {
		return "CI builds and proves them when it publishes (rtly init --ci writes the file)."
	}

	command := "rtly claims"
	if dir != "." {
		command += " " + dir
	}

	return "To prove them on this machine, run: " + command
}

// archiveFiles lists what an archive holds, and warns of the home folders it would publish.
func archiveFiles(archive []byte) ([]pack.File, []string, error) {
	dir, err := os.MkdirTemp("", "rtly-archive-*")
	if err != nil {
		return nil, nil, fmt.Errorf("list the archive: %w", err)
	}

	defer func() { _ = os.RemoveAll(dir) }() //nolint:errcheck // a temporary folder

	root := filepath.Join(dir, "files")

	err = fetch.Extract(archive, root)
	if err != nil {
		return nil, nil, err //nolint:wrapcheck // worded by fetch
	}

	var files []pack.File

	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}

		info, err := entry.Info()
		if err != nil {
			return err //nolint:wrapcheck // wrapped below
		}

		name, err := filepath.Rel(root, path)
		files = append(files, pack.File{Path: filepath.ToSlash(name), Size: info.Size()})

		return err //nolint:wrapcheck // wrapped below
	})
	if err != nil {
		return nil, nil, fmt.Errorf("list the archive: %w", err)
	}

	return files, append(pack.HomePaths(root, files), bundleWarnings(root, files)...), nil
}

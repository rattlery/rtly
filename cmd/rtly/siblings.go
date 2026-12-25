package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/swap"
)

type siblingKey struct{}

// siblingRun is what one publish keeps between its packages.
type siblingRun struct {
	// built has the manifest hash of each package about to be published, by name@version.
	built map[string]string
	// uploaded has each name@version this run has sent.
	uploaded map[string]bool
	// before has each rattlery.json this run rewrote, and wrote what it then held.
	before, wrote map[string][]byte
	// published names each sibling the hub has, in any version.
	published map[string]bool
	all       bool
}

func withSiblings(ctx context.Context) (context.Context, *siblingRun) {
	run := &siblingRun{
		built: map[string]string{}, before: map[string][]byte{}, published: map[string]bool{},
		uploaded: map[string]bool{}, wrote: map[string][]byte{}, all: false,
	}

	return context.WithValue(ctx, siblingKey{}, run), run
}

func siblingsOf(ctx context.Context) *siblingRun {
	if run, ok := ctx.Value(siblingKey{}).(*siblingRun); ok {
		return run
	}

	_, run := withSiblings(ctx)

	return run
}

// restore puts back each rattlery.json outside keep, the folders that were published.
func (run *siblingRun) restore(deps env, keep map[string]bool) {
	for path, raw := range run.before {
		if keep[filepath.Dir(path)] {
			continue
		}

		now, err := pack.ReadManifest(filepath.Dir(path))
		if err == nil && !bytes.Equal(now, run.wrote[path]) {
			warn(deps, []string{path + " was changed while rtly ran, so it is left as it is"})

			continue
		}

		err = swap.File(path, raw, newFilePerm)
		if err != nil {
			warn(deps, []string{err.Error()})
		}
	}
}

// stateAndWarn is stateSiblings with its warnings said.
func stateAndWarn(ctx context.Context, deps env, dir string) error {
	said, err := stateSiblings(ctx, deps, dir)
	warn(deps, said)

	return err
}

// stateSiblings writes into rattlery.json the packages that a local_path_override takes from a
// folder and that users get under the name the BUILD files use, and drops the others.
// It returns what to warn of, and fails where a sibling cannot be looked up or checked.
func stateSiblings(ctx context.Context, deps env, dir string) ([]string, error) {
	local := bazel.LocalDeps(dir)
	if len(local) == 0 {
		return nil, nil
	}

	man, ok := statedManifest(dir)
	if !ok {
		return nil, nil
	}

	found, said, err := withLocal(ctx, deps, dir, &man, local)
	if err != nil || slices.Equal(found, man.Deps) {
		return said, err
	}

	man.Deps = found

	err = siblingsOf(ctx).state(dir, &man)
	if err != nil {
		return said, fmt.Errorf(
			"nothing was uploaded: the dependencies could not be stated: %w",
			err,
		)
	}

	return said, nil
}

// withLocal gives the dependencies of man with the siblings of local as they can be stated.
func withLocal(
	ctx context.Context, deps env, dir string, man *manifest.Manifest, local []bazel.LocalDep,
) ([]manifest.Dep, []string, error) {
	var said []string

	locked := lockedNames(dir)
	out := slices.Clone(man.Deps)
	repos := map[string]string{}

	for _, from := range local {
		folder := folderOf(dir, from.Folder)

		sibling, wrong := siblingIn(folder)
		said = append(said, brokenFor(dir, man, from.Repo, folder, wrong)...)

		name := lock.Moved(sibling.Name)
		if name == "" || locked[name] || name == lock.Moved(man.Name) {
			continue
		}

		out = slices.DeleteFunc(out, func(old manifest.Dep) bool {
			return lock.Moved(old.Name) == name
		})

		hash, notes, err := siblingHash(ctx, deps, dir, name+"@"+sibling.Version)
		if err != nil {
			return nil, said, err
		}

		said = append(said, notes...)

		// The hub reads repository names from MODULE.bazel alone.
		if hash != "" && !from.Included {
			dep := manifest.Dep{Name: name, Version: sibling.Version, Manifest: hash}
			out = append(out, dep)
			repos[name] = from.Repo
		}
	}

	names := bazel.RepoNames(dir, out)
	out = slices.DeleteFunc(out, func(dep manifest.Dep) bool {
		return repos[dep.Name] != "" && names[repos[dep.Name]] != dep.Name
	})

	slices.SortFunc(out, func(a, b manifest.Dep) int { return strings.Compare(a.Name, b.Name) })

	return out, said, nil
}

// brokenFor warns of a sibling that cannot be read, and says what goes up for it.
func brokenFor(dir string, man *manifest.Manifest, repo, folder, wrong string) []string {
	if wrong == "" {
		return nil
	}

	// Where the file cannot give the name, the repository name finds the stated dependency.
	name := cmp.Or(folderName(folder), bazel.RepoNames(dir, man.Deps)[repo])

	for _, one := range man.Deps {
		if lock.Moved(one.Name) == name {
			return []string{"the dependency " + name + " goes up at " + one.Version +
				", which this " + pack.ManifestFile + " already states, since the one in " + folder +
				" is wrong: " + wrong}
		}
	}

	return []string{"this package goes up without the dependency in " + folder + ", since its " +
		pack.ManifestFile + " is wrong: " + wrong}
}

// siblingIn reads the package of a folder, and says what is wrong with one it cannot read.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func siblingIn(folder string) (manifest.Manifest, string) {
	var none manifest.Manifest

	raw, err := pack.ReadManifest(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return none, ""
	}

	if err != nil {
		return none, err.Error()
	}

	sibling, code := pack.Parse(raw)
	if code != "" {
		return none, pack.Refused(code, raw).Error()
	}

	return sibling, ""
}

func lockedNames(dir string) map[string]bool {
	names := map[string]bool{}

	file, err := lock.Read(dir)
	if err != nil {
		return names
	}

	for _, row := range file.Packages {
		names[row.Name] = true
	}

	return names
}

// siblingHash names the manifest that users of spec get: the published one, or else the one
// this run is about to publish.
// It is empty for a version that was never published and is not about to be.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func siblingHash(ctx context.Context, deps env, dir, spec string) (string, []string, error) {
	run := siblingsOf(ctx)
	// The witness may not have signed what this run has just sent.
	if deps.client == nil || run.uploaded[spec] {
		return run.built[spec], nil, nil
	}

	name, version, _ := strings.Cut(spec, "@")
	owner, pkg := lock.SplitName(name)
	asked := fetch.Spec{Owner: owner, Name: pkg, Version: version}

	client, err := newFetch(deps)
	if err != nil {
		return "", nil, unresolved(spec, err)
	}

	released, err := client.Released(ctx, asked)

	if err != nil && !fetch.NeverPublished(err) {
		return "", nil, unresolved(spec, err)
	}

	run.published[name] = released.SHA256 != "" || released.Newest != ""

	if released.SHA256 == "" {
		return run.built[spec], nil, nil
	}

	return hashOf(ctx, client, dir, asked, &released)
}

// hashOf is the manifest hash of a version the hub lists, and what to warn of with it.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func hashOf(
	ctx context.Context,
	client *fetch.Client,
	dir string,
	asked fetch.Spec,
	released *fetch.Release,
) (string, []string, error) {
	spec := asked.Full() + "@" + asked.Version

	hash, said, err := listedHash(ctx, client, dir, asked)
	if err != nil {
		return "", nil, unresolved(spec, err)
	}

	if released.Yanked {
		said = append(said, "the dependency "+spec+" is yanked: to depend on another, raise "+
			"the version in its "+pack.ManifestFile+", then run rtly publish --all")
	}

	return hash, said, nil
}

// listedHash is the manifest hash of a version the hub lists, signed by the witness or not.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func listedHash(
	ctx context.Context, client *fetch.Client, dir string, asked fetch.Spec,
) (string, []string, error) {
	hash, err := client.ManifestHash(ctx, dir, asked)
	if !errors.Is(err, fetch.ErrUnwitnessed) {
		return hash, nil, err //nolint:wrapcheck // worded by the caller
	}

	hash, err = client.UnsignedManifestHash(ctx, asked)

	return hash, []string{"the dependency " + asked.Full() + "@" + asked.Version +
		" still waits for its witness, so it is stated as the hub lists it"}, err //nolint:wrapcheck // the caller words it
}

func unresolved(spec string, err error) error {
	return fmt.Errorf("nothing was uploaded: the dependency %s could not be looked up, "+
		"so run this again once this is solved: %w", spec, err)
}

// state writes man into the rattlery.json of dir, and keeps what to put back.
func (run *siblingRun) state(dir string, man *manifest.Manifest) error {
	raw, err := pack.ReadManifest(dir)
	if err != nil {
		return err //nolint:wrapcheck // worded by pack
	}

	path := filepath.Join(dir, pack.ManifestFile)
	// A file that changed since rtly last wrote it is the user's, and is what to put back.
	if run.before[path] == nil || !bytes.Equal(raw, run.wrote[path]) {
		run.before[path] = raw
	}

	err = pack.State(dir, man)
	if err != nil {
		return err //nolint:wrapcheck // worded by pack
	}

	run.wrote[path], err = pack.ReadManifest(dir)

	return err //nolint:wrapcheck // worded by pack
}

func statedManifest(dir string) (manifest.Manifest, bool) {
	var none manifest.Manifest

	raw, err := pack.ReadManifest(dir)
	if err != nil {
		return none, false
	}

	man, code := pack.Parse(raw)

	return man, code == ""
}

func folderOf(dir, folder string) string {
	if filepath.IsAbs(folder) {
		return folder
	}

	return filepath.Join(dir, filepath.FromSlash(folder))
}

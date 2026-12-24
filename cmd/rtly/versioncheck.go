package main

import (
	"context"
	"net/http"
	"strings"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/pack"
	"golang.org/x/mod/semver"
)

// takenError is the hub's refusal of a used version, known before the build.
type takenError struct {
	*hub.RefusedError

	fix string
}

func (e takenError) Unwrap() error { return e.RefusedError }

// versionNotes says where the version that goes out may not be the one meant, and
// refuses one that the hub already holds with other files. A silent hub changes nothing.
func versionNotes(
	ctx context.Context, deps env, dir string, packed *pack.Result,
) ([]string, error) {
	if packed.Name == "" {
		return nil, nil
	}

	name, version := lock.Moved(packed.Name), packed.Version
	released := askReleased(ctx, deps, name, version)

	module := initman.ModuleVersion(dir)
	init := initIn(dir)
	notes := mismatch(module, version, init, released.SHA256 != "")

	if newerVersion(released.Newest, version) {
		notes = append(
			notes,
			version+" is older than "+released.Newest+", which is already on the hub",
		)
	}

	sum, _, err := ownerkey.ArchiveSum(packed.Archive)
	if err != nil || released.SHA256 == "" || released.SHA256 == sum {
		return notes, nil //nolint:nilerr // the hub judges an archive that cannot be read
	}

	return notes, taken(name+" "+version, module, version, init)
}

func checkPacked(ctx context.Context, deps env, opts *publishOpts, packed *pack.Result) error {
	err := sameAsListed(ctx, packed)
	if err != nil {
		return err
	}

	err = confirmedIfPacked(opts.confirm, packed)
	if err != nil {
		return err
	}

	notes, refused := versionNotes(ctx, deps, opts.dir, packed)
	warn(deps, notes)

	return refused
}

func mismatch(module, version, init string, published bool) []string {
	switch {
	case module == "" || module == version:
		return nil
	case published && newerVersion(module, version):
		return []string{"you bumped MODULE.bazel to " + module + ", but rattlery.json still says " +
			version + ", which is already published, so " + module + " is not published: run " +
			init + ", then rtly publish"}
	default:
		return []string{"MODULE.bazel says " + module + " but rattlery.json says " + version +
			", and " + version + " is what gets published: to publish " + module +
			" instead, run " + init}
	}
}

func taken(release, module, version, init string) takenError {
	refused := takenError{
		RefusedError: &hub.RefusedError{
			Status:  http.StatusConflict,
			Code:    codeVersionExists,
			Message: release + " is already published with other files, and a version is never reused",
			Doubt:   nil,
		},
		fix: "",
	}

	switch {
	case module == "":
	case newerVersion(module, version):
		refused.fix = "run " + init + ", then rtly publish again"
	default:
		refused.fix = "set a higher version in MODULE.bazel, run " + init + ", then rtly publish again"
	}

	return refused
}

// dryVersionNotes is versionNotes where a refusal is only foretold, since a dry run exits 0.
func dryVersionNotes(ctx context.Context, deps env, dir string, packed *pack.Result) []string {
	notes, refused := versionNotes(ctx, deps, dir, packed)
	if refused == nil {
		return notes
	}

	said := withFix(refused, publishRun{ci: false, gitlab: false, archive: false, signed: false})

	return append(notes, "publish would stop here: "+strings.TrimSuffix(said.Error(), "."))
}

// askReleased is empty where the hub cannot say.
func askReleased(ctx context.Context, deps env, name, version string) fetch.Release {
	var unknown fetch.Release

	if deps.client == nil {
		return unknown
	}

	client, err := newFetch(deps)
	if err != nil {
		return unknown
	}

	ctx, cancel := context.WithTimeout(ctx, earlierWait)
	defer cancel()

	owner, pkg := lock.SplitName(name)

	released, err := client.Released(ctx, fetch.Spec{Owner: owner, Name: pkg, Version: version})
	if err != nil {
		return unknown
	}

	return released
}

func newerVersion(version, than string) bool {
	return version != "" && semver.Compare("v"+version, "v"+than) > 0
}

func initIn(dir string) string {
	if dir == "." {
		return "rtly init"
	}

	return "rtly init " + dir
}

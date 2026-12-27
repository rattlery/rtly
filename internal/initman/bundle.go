package initman

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	ArchiveFile = "archive.tar.gz"
	ClaimsFile  = "claims.json"
	NoticeFile  = "IMPORTED"
	moduleFile  = "MODULE.bazel"
	dirMode     = swap.DirPerm
)

var (
	ErrExportSubst = errors.New(
		"the project uses export-subst in .gitattributes, so its archive is not reproducible: " +
			"remove the export-subst lines, commit, then run rtly publish",
	)
	ErrNoDate = errors.New("a GPL-family licence needs --date YYYY-MM-DD for the change notice")

	exportSubst = regexp.MustCompile(`(?m)^[^#\n]*\sexport-subst(\s|$)`)
	//nolint:gochecknoglobals // fixed list of root files a pack leaves out
	rootDrops = []string{"WORKSPACE", "REPO.bazel"}
)

//nolint:cyclop // one bundle told in steps
func Bundle(ctx context.Context, dir, out, date string, opts *Options) error {
	err := check(dir, date, opts)
	if err != nil {
		return err
	}

	tree, err := os.MkdirTemp("", "rtly-pack-")
	if err != nil {
		return fmt.Errorf("make work folder: %w", err)
	}

	defer os.RemoveAll(tree) //nolint:errcheck // a leftover temp folder is harmless

	added, err := copyProject(dir, tree)
	if err != nil {
		return err
	}

	err = pack.StateDeps(dir, tree)
	if err != nil {
		return err //nolint:wrapcheck // worded by pack
	}

	claimed, err := claimsOf(tree, opts)
	if err != nil {
		return fmt.Errorf("read claims: %w", err)
	}

	drops := rootDrops

	ignored := pack.Ignored(dir, moduleFile)
	if ignored {
		drops = append([]string{moduleFile}, drops...)
	}

	dropped := dropRoot(tree, drops)

	if copyleft(opts.License) {
		err = writeNotice(tree, opts.Name, date, added, dropped)
		if err != nil {
			return err
		}
	}

	opts.draft = true

	_, err = writeFrom(ctx, tree, dir, opts)
	if err != nil {
		return err
	}

	packed, err := pack.Pack(tree)
	if err != nil {
		return fmt.Errorf("pack: %w", err)
	}

	if ignored && !opts.Prebuilt {
		warnModule(dir, packed.Deps, opts)
	}

	return writeOut(out, packed.Archive, claimed)
}

func copyProject(dir, tree string) ([]string, error) {
	err := pack.CopyTree(dir, tree)
	if err != nil {
		return nil, fmt.Errorf("copy project: %w", err)
	}

	return addLicence(dir, tree)
}

func warnModule(dir string, deps []manifest.Dep, opts *Options) {
	names := slices.Sorted(maps.Keys(bazel.RepoNames(dir, deps)))
	if len(names) == 0 {
		return
	}

	opts.Notes = append(opts.Notes, moduleFile+" is left out, since git ignores it, but the "+
		"libraries need it for @"+strings.Join(names, ", @")+": their proofs will fail on a builder")
}

func claimsOf(tree string, opts *Options) ([]byte, error) {
	if opts.Prebuilt {
		return claims.Empty(opts.Toolchain) //nolint:wrapcheck // worded by claims
	}

	//nolint:wrapcheck // worded by claims
	return claims.FromSource(tree, opts.Toolchain)
}

func writeOut(out string, archive, claimed []byte) error {
	err := os.MkdirAll(out, dirMode)
	if err != nil {
		return fmt.Errorf("make output folder: %w", err)
	}

	err = os.WriteFile(filepath.Join(out, ArchiveFile), archive, fileMode)
	if err != nil {
		return fmt.Errorf("write archive: %w", err)
	}

	err = os.WriteFile(filepath.Join(out, ClaimsFile), claimed, fileMode)
	if err != nil {
		return fmt.Errorf("write claims: %w", err)
	}

	return nil
}

func check(dir, date string, opts *Options) error {
	full := filepath.Join(dir, ".gitattributes")

	attrs, err := os.ReadFile(full) //nolint:gosec // fixed name in the project
	if err == nil && exportSubst.Match(attrs) {
		return ErrExportSubst
	}

	if copyleft(opts.License) && date == "" {
		return ErrNoDate
	}

	return nil
}

func copyleft(licence string) bool {
	return strings.HasPrefix(licence, "GPL") || strings.HasPrefix(licence, "AGPL") ||
		strings.HasPrefix(licence, "LGPL")
}

// addLicence gives a package below the repository root the licence the repository states.
func addLicence(dir, tree string) ([]string, error) {
	where := placeOf(dir)
	if where.sub == "" || hasLicenceFile(tree) {
		return nil, nil
	}

	names := pack.LicenceNames(where.root)
	for _, name := range names {
		from, into := filepath.Join(where.root, name), filepath.Join(tree, name)

		raw, err := os.ReadFile(from) //nolint:gosec // the repository's licence
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}

		err = os.WriteFile(into, raw, fileMode) //nolint:gosec // inside the work folder
		if err != nil {
			return nil, fmt.Errorf("copy %s: %w", name, err)
		}
	}

	return names, nil
}

func writeNotice(tree, name, date string, added, dropped []string) error {
	notice := fmt.Sprintf(
		"%s was imported unchanged from its source on %s, with these changes.\nAdded: %s\nDropped: %s\n",
		name,
		date,
		strings.Join(append([]string{pack.ManifestFile, NoticeFile}, added...), ", "),
		strings.Join(dropped, ", "),
	)

	err := os.WriteFile(filepath.Join(tree, NoticeFile), []byte(notice), fileMode)
	if err != nil {
		return fmt.Errorf("write notice: %w", err)
	}

	return nil
}

func dropRoot(tree string, names []string) []string {
	var dropped []string

	for _, name := range names {
		if os.Remove(filepath.Join(tree, name)) == nil {
			dropped = append(dropped, name)
		}
	}

	return dropped
}

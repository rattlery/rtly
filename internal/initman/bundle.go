package initman

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/pack"
)

const (
	ArchiveFile = "archive.tar.gz"
	ClaimsFile  = "claims.json"
	NoticeFile  = "IMPORTED"
	dirMode     = 0o750
)

var (
	ErrExportSubst = errors.New(
		"the project uses export-subst in .gitattributes, so its archive is not reproducible",
	)
	ErrNoDate = errors.New("a GPL-family licence needs --date YYYY-MM-DD for the change notice")

	exportSubst = regexp.MustCompile(`(?m)^[^#\n]*\sexport-subst(\s|$)`)
	//nolint:gochecknoglobals // fixed list of files the checker refuses at the archive root
	rootDrops = []string{"MODULE.bazel", "WORKSPACE", "REPO.bazel"}
)

func Bundle(ctx context.Context, dir, out, date, folder string, opts *Options) error {
	err := check(dir, date, opts)
	if err != nil {
		return err
	}

	tree, err := os.MkdirTemp("", "rtly-pack-")
	if err != nil {
		return fmt.Errorf("make work folder: %w", err)
	}

	defer os.RemoveAll(tree) //nolint:errcheck // a leftover temp folder is harmless

	err = copyTree(dir, tree)
	if err != nil {
		return err
	}

	claimed, err := claimsOf(tree, folder, opts)
	if err != nil {
		return fmt.Errorf("read claims: %w", err)
	}

	dropped := dropRoot(tree)

	if copyleft(opts.License) {
		err = writeNotice(tree, opts.Name, date, dropped)
		if err != nil {
			return err
		}
	}

	_, err = Write(ctx, tree, opts)
	if err != nil {
		return err
	}

	packed, err := pack.Pack(tree)
	if err != nil {
		return fmt.Errorf("pack: %w", err)
	}

	return writeOut(out, packed.Archive, claimed)
}

func claimsOf(tree, folder string, opts *Options) ([]byte, error) {
	if opts.Prebuilt {
		return claims.Empty(opts.Toolchain) //nolint:wrapcheck // worded by claims
	}

	//nolint:wrapcheck // worded by claims
	return claims.FromSource(tree, opts.Toolchain, opts.Name, folder)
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

func writeNotice(tree, name, date string, dropped []string) error {
	notice := fmt.Sprintf(
		"%s was imported unchanged from its source on %s, with these changes.\nAdded: %s, %s\nDropped: %s\n",
		name,
		date,
		pack.ManifestFile,
		NoticeFile,
		strings.Join(dropped, ", "),
	)

	err := os.WriteFile(filepath.Join(tree, NoticeFile), []byte(notice), fileMode)
	if err != nil {
		return fmt.Errorf("write notice: %w", err)
	}

	return nil
}

func dropRoot(tree string) []string {
	var dropped []string

	for _, name := range rootDrops {
		if os.Remove(filepath.Join(tree, name)) == nil {
			dropped = append(dropped, name)
		}
	}

	return dropped
}

func copyTree(from, dest string) error {
	files, err := pack.Sources(from)
	if err != nil {
		return fmt.Errorf("list files: %w", err)
	}

	for _, file := range files {
		rel := filepath.FromSlash(file.Path)
		src := filepath.Join(from, rel)

		raw, err := os.ReadFile(src) //nolint:gosec // the project
		if err != nil {
			return fmt.Errorf("read %s: %w", file.Path, err)
		}

		target := filepath.Join(dest, rel)

		err = os.MkdirAll(filepath.Dir(target), dirMode)
		if err != nil {
			return fmt.Errorf("copy %s: %w", file.Path, err)
		}

		err = os.WriteFile(target, raw, fileMode) //nolint:gosec // inside the work folder
		if err != nil {
			return fmt.Errorf("copy %s: %w", file.Path, err)
		}
	}

	return nil
}

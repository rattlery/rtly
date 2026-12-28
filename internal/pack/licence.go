package pack

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing/fstest"
	"time"
)

var (
	//nolint:gochecknoglobals // fixed table
	usualLicences = []string{"LICENSE", "LICENSE.md", "LICENSE.txt", "COPYING"}
	proofExts     = []string{".rt", ".rs", ".antt"} //nolint:gochecknoglobals // fixed table
	plainLicence  = regexp.MustCompile(
		`^(?i:(?:(?:un)?licen[cs]e|copying)(?:\.(?:md|markdown|rst|txt))?)$`,
	)
	SplitLicence = regexp.MustCompile(
		`^(?i:licen[cs]e)[-_.](?i:(apache|mit|bsd|mpl|isc))(?i:[-_.0-9a-z]*)$`,
	)
)

func isLicence(name string) bool {
	return plainLicence.MatchString(name) || SplitLicence.MatchString(name)
}

func PlainLicences(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var names []string

	for _, entry := range entries {
		if plainLicence.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}

	rank := func(name string) int {
		at := slices.Index(usualLicences, name)
		if at < 0 {
			return len(usualLicences)
		}

		return at
	}

	slices.SortStableFunc(names, func(a, b string) int { return rank(a) - rank(b) })

	return names
}

var anyLicence = regexp.MustCompile(`^(?i:(?:un)?licen[cs]es?|copying|copyright)` +
	`(?:[-_.](?i:(?:apache|mit|bsd|mpl|isc|zlib|boost|cc0|a?gpl|lgpl|lesser|only|or|later|` +
	`third|party|notices?)(?:v?[0-9]+)?|v?[0-9]+))*(?:\.(?i:md|markdown|rst|txt))?$`)

func ownLicence(name string) bool { return anyLicence.MatchString(name) }

// HasOwnLicence tells that a folder states a licence in any spelling, so it gets no other.
func HasOwnLicence(dir string, files []File) bool {
	if slices.ContainsFunc(files, func(file File) bool {
		top, _, _ := strings.Cut(file.Path, "/")

		return ownLicence(top)
	}) {
		return true
	}

	entries, err := os.ReadDir(dir)

	return err == nil && slices.ContainsFunc(entries, func(entry fs.DirEntry) bool {
		return ownLicence(entry.Name()) && !Ignored(dir, entry.Name())
	})
}

var licenceTexts = []struct{ id, all string }{ //nolint:gochecknoglobals // fixed table
	{"Apache-2.0", "apache license|version 2.0"},
	// Before the GPL family, which its text names as secondary licences.
	{"MPL-2.0", "mozilla public license|2.0"},
	{"AGPL-3.0-only", "gnu affero general public license|version 3"},
	{"LGPL-3.0-only", "this version of the gnu lesser general public license"},
	{"GPL-3.0-only", "gnu general public license|version 3"},
	{"Unlicense", "this is free and unencumbered software"},
	{"BSD-3-Clause", "redistribution and use in source and binary forms|neither the name"},
	{"BSD-2-Clause", "redistribution and use in source and binary forms|this software is provided"},
	{"ISC", "permission to use, copy, modify, and/or distribute this software"},
	{"MIT", "permission is hereby granted, free of charge"},
}

const (
	gplName  = "gnu general public license"
	agplName = "gnu affero general public license"
)

// LicenceID is the SPDX id of the licence that the text states, or empty.
func LicenceID(raw []byte) string {
	text := strings.ToLower(string(raw))

	if gpl := strings.Index(text, gplName); gpl >= 0 && gpl < strings.Index(text, agplName) {
		text = strings.ReplaceAll(text, agplName, "")
	}

	for _, entry := range licenceTexts {
		if !slices.ContainsFunc(strings.Split(entry.all, "|"), func(phrase string) bool {
			return !strings.Contains(text, phrase)
		}) {
			return entry.id
		}
	}

	return ""
}

func baseID(id string) string {
	return strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(id, "+"), "-only"), "-or-later")
}

// Lendable gives the licence files of the repository at root that a package stating the
// licence takes, or why it takes none.
//
//nolint:nonamedreturns // names document two results
func Lendable(root, stated string) (lent map[string][]byte, why string) {
	names := LicenceNames(root)
	if len(names) == 0 {
		return nil, unfollowed(root)
	}

	ids := strings.Fields(strings.NewReplacer(" OR ", " ", " AND ", " ").Replace(stated))
	found := map[string]bool{}
	out := map[string][]byte{}
	other := false

	for _, name := range names {
		full := filepath.Join(root, name)

		raw, err := os.ReadFile(full) //nolint:gosec // the repository's licence
		if err != nil {
			return nil, "the repository's " + name + " is not added, since it cannot be read"
		}

		held := baseID(LicenceID(raw))

		idx := slices.IndexFunc(ids, func(id string) bool { return baseID(id) == held })
		if idx < 0 {
			other = true
		} else {
			found[ids[idx]] = true
		}

		out[name] = raw
	}

	if other || len(found) != len(ids) {
		return nil, "the repository's " + strings.Join(names, " and ") +
			" is not added to the package, since rtly cannot tell that it holds " + stated +
			", the licence rattlery.json names: to ship a licence, put its file in this folder"
	}

	return out, ""
}

func statedLicence(dir string) string {
	raw, err := ReadManifest(dir)
	if err != nil {
		return ""
	}

	var man struct {
		License string `json:"license"`
	}

	if json.Unmarshal(raw, &man) != nil {
		return ""
	}

	return man.License
}

// licenceNote says why a folder below the repository root ships no licence, or is empty.
func licenceNote(dir string, files []File) string {
	spot, stated := Place(dir), statedLicence(dir)
	if spot.Sub == "" || stated == "" || HasOwnLicence(dir, files) {
		return ""
	}

	_, why := Lendable(spot.Root, stated)

	return why
}

// unfollowed says why a root licence that is a link is not lent, or is empty.
func unfollowed(root string) string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}

	for _, entry := range entries {
		if isLicence(entry.Name()) && entry.Type()&fs.ModeSymlink != 0 {
			return "the repository's " + entry.Name() + " is not added to the package, since it " +
				"is a link that rtly does not follow: to ship a licence, put its file in this folder"
		}
	}

	return ""
}

// LicenceNames lists the licence files at the top of a folder.
func LicenceNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var names []string

	for _, entry := range entries {
		if isLicence(entry.Name()) && regularWithin(dir, entry) {
			names = append(names, entry.Name())
		}
	}

	return names
}

func regularWithin(dir string, entry fs.DirEntry) bool {
	if entry.Type()&fs.ModeSymlink == 0 {
		return entry.Type().IsRegular()
	}

	_, err := follow(dir, filepath.Join(dir, entry.Name()), entry.Name())

	return err == nil
}

// Spot is a folder in its repository: Sub is empty at the root.
type Spot struct{ Root, Sub string }

// Place finds the repository a folder is in.
func Place(dir string) Spot {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Spot{dir, ""}
	}

	for root := abs; ; root = filepath.Dir(root) {
		_, err = os.Lstat(filepath.Join(root, ".git"))
		if err == nil {
			rel, relErr := filepath.Rel(root, abs)
			if relErr != nil || rel == "." {
				break
			}

			return Spot{root, filepath.ToSlash(rel)}
		}

		if filepath.Dir(root) == root {
			break
		}
	}

	return Spot{abs, ""}
}

type lender func(dir string, files []File) ([]File, fstest.MapFS, error)

func asTheyAre(_ string, files []File) ([]File, fstest.MapFS, error) {
	return files, fstest.MapFS{}, nil
}

// withLicences adds the repository's licence files to a package below its root that ships none.
func withLicences(dir string, files []File) ([]File, fstest.MapFS, error) {
	spot := Place(dir)
	added := fstest.MapFS{}

	if spot.Sub == "" || HasOwnLicence(dir, files) {
		return files, added, nil
	}

	lent, _ := Lendable(spot.Root, statedLicence(dir))
	if len(lent) == 0 {
		return files, added, nil
	}

	files = slices.Clone(files)

	for name, raw := range lent {
		added[name] = &fstest.MapFile{Data: raw, Mode: 0, ModTime: time.Time{}, Sys: nil}
		files = append(files, File{Path: name, Size: int64(len(raw))})
	}

	slices.SortFunc(files, func(a, b File) int { return strings.Compare(a.Path, b.Path) })

	return files, added, nil
}

func byName(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) }

// overlay puts the files of over, all at the top, in place of or beside those of the folder.
func overlay(entries []fs.DirEntry, over fstest.MapFS) ([]fs.DirEntry, error) {
	entries = slices.DeleteFunc(entries, func(entry fs.DirEntry) bool {
		return over[entry.Name()] != nil
	})

	added, err := over.ReadDir(".")
	if err != nil {
		return nil, fmt.Errorf("read added files: %w", err)
	}

	entries = append(entries, added...)
	slices.SortFunc(entries, byName)

	return entries, nil
}

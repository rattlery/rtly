package initman

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rattlery/rtly/internal/pack"
)

var notSlug = regexp.MustCompile(`[^a-z0-9-]+`)

// place is a project folder inside its repository: sub is empty at the root.
type place struct{ root, sub, slug string }

func placeOf(dir string) place {
	spot := pack.Place(dir)
	if spot.Sub == "" {
		return place{spot.Root, "", ""}
	}

	slug := nameSlug(spot.Sub)
	if slug == "" {
		// An empty prefix would share the root's tags, and one workflow file and job name.
		sum := sha256.Sum256([]byte(spot.Sub))
		slug = "folder-" + hex.EncodeToString(sum[:4])
	}

	return place{spot.Root, spot.Sub, slug}
}

// FolderSlug is what a package below the repository root is named after, or empty where the
// folder's name gives none.
func FolderSlug(dir string) string {
	return nameSlug(pack.Place(dir).Sub)
}

func nameSlug(sub string) string {
	return strings.Trim(notSlug.ReplaceAllString(strings.ToLower(filepath.Base(sub)), "-"), "-")
}

// ReleasePrefix is TagPrefix, or empty where this package's GitLab include sets none.
func ReleasePrefix(dir string) string {
	where := placeOf(dir)
	raw, err := os.ReadFile(filepath.Join(where.root, ".gitlab-ci.yml"))

	item := includeOf(strings.ReplaceAll(string(raw), "\r\n", "\n"), "-"+where.slug)
	if err != nil || where.sub == "" || item == "" {
		return TagPrefix(dir)
	}

	for line := range strings.Lines(item) {
		value, found := strings.CutPrefix(strings.TrimSpace(line), "prefix:")
		if found && strings.Trim(strings.TrimSpace(value), `"'`) != "" {
			return TagPrefix(dir)
		}
	}

	return ""
}

// TagPrefix is what a release tag starts with for a package below the repository root.
func TagPrefix(dir string) string {
	return placeOf(dir).prefix()
}

func (p place) prefix() string {
	if p.slug == "" {
		return ""
	}

	return p.slug + "-"
}

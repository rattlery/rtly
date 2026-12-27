package initman

import (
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

	slug := notSlug.ReplaceAllString(strings.ToLower(filepath.Base(spot.Sub)), "-")

	return place{spot.Root, spot.Sub, strings.Trim(slug, "-")}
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

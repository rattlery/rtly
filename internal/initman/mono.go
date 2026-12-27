package initman

import (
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

// TagPrefix is what a release tag starts with for a package below the repository root.
func TagPrefix(dir string) string {
	slug := placeOf(dir).slug
	if slug == "" {
		return ""
	}

	return slug + "-"
}

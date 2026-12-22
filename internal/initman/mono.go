package initman

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var notSlug = regexp.MustCompile(`[^a-z0-9-]+`)

// place is a project folder inside its repository: sub is empty at the root.
type place struct{ root, sub, slug string }

func placeOf(dir string) place {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return place{dir, "", ""}
	}

	for root := abs; ; root = filepath.Dir(root) {
		_, err = os.Lstat(filepath.Join(root, ".git"))
		if err == nil {
			rel, relErr := filepath.Rel(root, abs)
			if relErr != nil || rel == "." {
				break
			}

			slug := notSlug.ReplaceAllString(strings.ToLower(filepath.Base(abs)), "-")

			return place{root, filepath.ToSlash(rel), strings.Trim(slug, "-")}
		}

		if filepath.Dir(root) == root {
			break
		}
	}

	return place{abs, "", ""}
}

// TagPrefix is what a release tag starts with for a package below the repository root.
func TagPrefix(dir string) string {
	slug := placeOf(dir).slug
	if slug == "" {
		return ""
	}

	return slug + "-"
}

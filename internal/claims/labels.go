package claims

import (
	"os"
	"path/filepath"
	"regexp"
)

var libraryName = regexp.MustCompile(`\brattle_library\s*\([^)]*?\bname\s*=\s*"([^"]+)"`)

// Libraries lists the rattle_library targets of a package, such as //:name or //folder:name.
func Libraries(dir string) ([]string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err //nolint:wrapcheck // the caller only skips the hint
	}

	found, err := layoutOf(abs)
	if err != nil {
		return nil, err
	}

	var out []string

	for _, folder := range found.claimed {
		label := "//" + folder
		if folder == "." {
			label = "//"
		}

		for _, name := range buildFiles() {
			file := filepath.Join(abs, filepath.FromSlash(folder), name)

			raw, readErr := os.ReadFile(file) //nolint:gosec // the package
			if readErr != nil {
				continue
			}

			for _, match := range libraryName.FindAllStringSubmatch(string(raw), -1) {
				out = append(out, label+":"+match[1])
			}

			break
		}
	}

	return out, nil
}

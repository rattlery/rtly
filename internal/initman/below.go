package initman

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/pack"
)

const belowDepth = 3

// ProjectsBelow lists the folders under dir that hold a Rattle project of their own, where dir
// itself is none.
func ProjectsBelow(dir string) []string {
	for _, name := range []string{moduleName, MaracaFile, CargoFile, pack.ManifestFile} {
		_, err := os.Lstat(filepath.Join(dir, name))
		if err == nil {
			return nil
		}
	}

	out := projects(os.DirFS(dir))
	slices.Sort(out)

	return slices.Compact(out)
}

// OnlyBelow reports a folder that holds projects in subfolders and no source of its own.
func OnlyBelow(dir string) bool {
	for _, name := range []string{libSource, mainSource} {
		_, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name)))
		if err == nil {
			return false
		}
	}

	return len(ProjectsBelow(dir)) > 0
}

func projects(files fs.FS) []string {
	var out []string

	seen := 0
	visit := func(name string, entry fs.DirEntry, err error) error {
		seen++

		switch {
		case seen > maxEntries:
			return fs.SkipAll
		case err != nil, entry.IsDir() && tooDeep(name, entry.Name()):
			return fs.SkipDir
		case !entry.IsDir() && path.Dir(name) != "." && marks(files, name):
			out = append(out, path.Dir(name))
		default:
		}

		return nil
	}
	_ = fs.WalkDir(files, ".", visit) //nolint:errcheck // what cannot be read is not listed

	return out
}

func tooDeep(name, base string) bool {
	return name != "." && (skipped(base) || strings.Count(name, "/") >= belowDepth)
}

func marks(files fs.FS, name string) bool {
	switch path.Base(name) {
	case MaracaFile, CargoFile:
		return true
	case moduleName:
		return buildsRattle(files, path.Dir(name))
	default:
		return false
	}
}

// buildsRattle looks at the BUILD files of a module's own folder and the ones right below.
func buildsRattle(files fs.FS, dir string) bool {
	for _, pattern := range []string{"BUILD*", "*/BUILD*"} {
		found, err := fs.Glob(files, path.Join(dir, pattern))
		if err != nil {
			continue
		}

		if slices.ContainsFunc(found, func(name string) bool { return namesRattle(files, name) }) {
			return true
		}
	}

	return false
}

func namesRattle(files fs.FS, name string) bool {
	info, err := fs.Stat(files, name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSourceRead {
		return false
	}

	raw, err := fs.ReadFile(files, name)

	return err == nil && strings.Contains(string(raw), "@rattle//")
}

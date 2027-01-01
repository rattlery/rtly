package pack

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"sync"
)

// Listing walks a package folder at its first use and keeps the answer: make a new one after
// anything may have written to the folder.
type Listing struct {
	walk func() ([]File, omitted, error)
	Dir  string
}

func NewListing(dir string) *Listing {
	dir = target(dir)

	var (
		files []File
		left  omitted
		err   error
	)

	once := sync.OnceFunc(func() { files, left, err = list(dir) })

	return &Listing{Dir: dir, walk: func() ([]File, omitted, error) {
		once()

		return files, left, err
	}}
}

// target is where dir leads when it is itself a junction or a symlink, which a walk does not enter.
func target(dir string) string {
	const hops = 40

	for range hops {
		next, err := os.Readlink(filepath.Clean(dir))
		if err != nil {
			break
		}

		if !filepath.IsAbs(next) {
			next = filepath.Join(filepath.Dir(filepath.Clean(dir)), next)
		}

		dir = next
	}

	return dir
}

// Without is the same walk less the files directly in out that own picks,
// and says in one line what that takes from the files.
//
//nolint:nonamedreturns // gocritic asks for names
func (l *Listing) Without(out string, own func(name string) bool) (without *Listing, note string) {
	made, err := os.Stat(out)
	if err != nil {
		return l, ""
	}

	inside := func(name string) bool {
		info, statErr := os.Stat(filepath.Join(l.Dir, filepath.FromSlash(path.Dir(name))))

		return statErr == nil && os.SameFile(made, info) && own(name)
	}
	files, left, err := l.walk()

	var dropped []string

	kept := slices.DeleteFunc(slices.Clone(files), func(file File) bool {
		found := inside(file.Path)
		if found {
			dropped = append(dropped, file.Path)
		}

		return found
	})
	left.kept = slices.DeleteFunc(slices.Clone(left.kept), inside)
	left.ignored = slices.DeleteFunc(slices.Clone(left.ignored), inside)
	left.unholdable = slices.DeleteFunc(slices.Clone(left.unholdable), inside)
	without = &Listing{
		Dir:  l.Dir,
		walk: func() ([]File, omitted, error) { return kept, left, err },
	}

	if len(dropped) == 0 {
		return without, ""
	}

	return without, "Left out of the archive, as a packed bundle: " + shown(dropped)
}

// In is the same walk under another spelling of the folder.
func (l *Listing) In(dir string) *Listing { return &Listing{Dir: dir, walk: l.walk} }

package pack

import (
	"os"
	"path/filepath"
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

// In is the same walk under another spelling of the folder.
func (l *Listing) In(dir string) *Listing { return &Listing{Dir: dir, walk: l.walk} }

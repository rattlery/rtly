package pack

import "sync"

// Listing walks a package folder at its first use and keeps the answer: make a new one after
// anything may have written to the folder.
type Listing struct {
	walk func() ([]File, omitted, error)
	Dir  string
}

func NewListing(dir string) *Listing {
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

// In is the same walk under another spelling of the folder.
func (l *Listing) In(dir string) *Listing { return &Listing{Dir: dir, walk: l.walk} }

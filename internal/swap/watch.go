package swap

import (
	"bytes"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"sync"
)

// Watch keeps what a run knows some files to hold, so that an edit by another program shows.
type Watch struct {
	known  map[string]holding
	edited map[string]bool
}

type holding struct {
	data  []byte
	there bool
}

var (
	watching sync.Mutex //nolint:gochecknoglobals // guards watches
	watches  []*Watch   //nolint:gochecknoglobals // told of every write, wherever it comes from
)

// NewWatch watches files until Close. A nil text is a file that is not there.
func NewWatch(files map[string][]byte) *Watch {
	watch := &Watch{known: map[string]holding{}, edited: map[string]bool{}}

	for name, data := range files {
		watch.known[absolute(name)] = holding{data: data, there: data != nil}
	}

	watching.Lock()
	defer watching.Unlock()

	watches = append(watches, watch)

	return watch
}

func (w *Watch) Close() {
	watching.Lock()
	defer watching.Unlock()

	watches = slices.DeleteFunc(watches, func(other *Watch) bool { return other == w })
}

// Edited reports that path holds, or once held, a text that no write of this run gave it.
func (w *Watch) Edited(path string) bool {
	name := absolute(path)

	watching.Lock()
	defer watching.Unlock()

	return w.edited[name] || !w.known[name].same(look(name))
}

// Tracked runs a write of path and notes what it found there and what it left.
func Tracked(path string, write func() error) error {
	name := absolute(path)
	before := look(name)
	err := write()
	after := look(name)

	watching.Lock()
	defer watching.Unlock()

	for _, w := range watches {
		if known, watched := w.known[name]; watched {
			w.edited[name] = w.edited[name] || !known.same(before)
			w.known[name] = after
		}
	}

	return err
}

func (h holding) same(other holding) bool {
	return h.there == other.there && bytes.Equal(h.data, other.data)
}

func look(path string) holding {
	data, err := Read(path)

	return holding{data: data, there: !errors.Is(err, fs.ErrNotExist)}
}

func absolute(path string) string {
	full, err := filepath.Abs(path)
	if err != nil {
		return path
	}

	return full
}

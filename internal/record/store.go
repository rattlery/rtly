// Package record keeps what the editor remembers of a project and compares it with what is there now.
package record

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/goals"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	dirPerm    = 0o700
	filePerm   = 0o600
	historyDir = "history"
)

var errNoCache = errors.New("there is no cache folder to keep the record in")

// Run is one check or test run of a project.
type Run struct {
	// Digest names the files the run read, and is empty where that is unknown.
	Digest string
	Report goals.Report
	// Took is 0 for a run the editor did not start itself.
	Took time.Duration
}

// Store is the folder that holds what is kept of one project, outside the project.
type Store struct{ dir string }

// Of gives the store of the project at root.
func Of(root string) Store {
	base := fetch.DefaultCacheDir()
	if base == "" {
		return Store{dir: ""}
	}

	full, err := filepath.EvalSymlinks(root)
	if err != nil {
		full = filepath.Clean(root)
	}

	if runtime.GOOS == "windows" {
		full = strings.ToLower(full)
	}

	sum := sha256.Sum256([]byte(full))

	return Store{dir: filepath.Join(base, "record", hex.EncodeToString(sum[:]))}
}

// Folder is a folder of its own in the store, for what is kept as files.
func (s Store) Folder(name string) (string, error) {
	if s.dir == "" {
		return "", errNoCache
	}

	return filepath.Join(s.dir, name), nil
}

// Save keeps value under name.
func (s Store) Save(name string, value any) error {
	file, err := s.Folder(name + ".json")
	if err != nil {
		return err
	}

	raw, err := json.Marshal(value)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(file), dirPerm)
	}

	if err == nil {
		err = swap.File(file, raw, filePerm)
	}

	if err != nil {
		return fmt.Errorf("keep the record: %w", err)
	}

	return nil
}

// Load reads what Save kept, and says false where nothing is kept.
func (s Store) Load(name string, into any) (bool, error) {
	file, err := s.Folder(name + ".json")
	if err != nil {
		return false, err
	}

	raw, err := swap.Read(file)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}

	if err == nil {
		err = json.Unmarshal(raw, into)
	}

	if err != nil {
		return false, fmt.Errorf("read the record: %w", err)
	}

	return true, nil
}

// Keep adds a run to the history, once for the time its report names.
func (s Store) Keep(run *Run) error {
	if run.Report.At.IsZero() {
		return nil
	}

	name := fmt.Sprintf("%s/%020d", historyDir, run.Report.At.UnixNano())

	var old Run

	known, err := s.Load(name, &old)
	if known && err == nil && run.Took == 0 {
		return nil
	}

	kept := *run
	// The compiler's whole output is large and no part of a history.
	kept.Report.Raw = ""

	return s.Save(name, &kept)
}

// History gives runs from the newest, count of them from the one at first, and how many there are.
func (s Store) History(first, count int) ([]Run, int, error) {
	dir, err := s.Folder(historyDir)
	if err != nil {
		return nil, 0, err
	}

	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, 0, fmt.Errorf("read the history: %w", err)
	}

	names := make([]string, 0, len(entries))

	for _, entry := range entries {
		if name, found := strings.CutSuffix(entry.Name(), ".json"); found {
			names = append(names, name)
		}
	}

	slices.Sort(names)
	slices.Reverse(names)

	var out []Run

	for _, name := range names[min(first, len(names)):min(first+count, len(names))] {
		var run Run

		found, err := s.Load(historyDir+"/"+name, &run)
		if found && err == nil {
			out = append(out, run)
		}
	}

	return out, len(names), nil
}

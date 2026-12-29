// Package keep stores a remembered hub login on this device.
package keep

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/zalando/go-keyring"
)

const (
	service  = "rtly"
	fileName = "login.json"
	dirMode  = 0o700
	fileMode = 0o600
)

// The file fallback is rewritten in place, so a Load beside a Save would read half of it.
var access sync.Mutex //nolint:gochecknoglobals // one keychain and file per process

type Entry struct {
	Pass  string `json:"pass"`
	Login string `json:"login"`
}

type Store struct {
	Hub string
	Dir string
}

func Default(hubURL string) *Store {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}

	return &Store{Hub: hubURL, Dir: filepath.Join(dir, "rtly")}
}

func (s *Store) Save(entry Entry) error {
	access.Lock()
	defer access.Unlock()

	data, err := json.Marshal(entry) //nolint:gosec // the pass is meant for the keychain
	if err != nil {
		return fmt.Errorf("encode login: %w", err)
	}

	if keyring.Set(service, s.Hub, string(data)) == nil {
		return s.forgetFile()
	}

	err = os.MkdirAll(s.Dir, dirMode)
	if err != nil {
		return fmt.Errorf("save login: %w", err)
	}

	err = os.WriteFile(s.path(), data, fileMode)
	if err != nil {
		return fmt.Errorf("save login: %w", err)
	}

	return nil
}

func (s *Store) Load() (Entry, bool) {
	access.Lock()
	defer access.Unlock()

	var entry Entry

	data, err := keyring.Get(service, s.Hub)
	if err != nil {
		raw, readErr := os.ReadFile(s.path())
		if readErr != nil {
			return entry, false
		}

		data = string(raw)
	}

	err = json.Unmarshal([]byte(data), &entry)

	return entry, err == nil && entry.Pass != ""
}

func (s *Store) Delete() error {
	access.Lock()
	defer access.Unlock()

	_ = keyring.Delete(service, s.Hub) //nolint:errcheck // no keychain entry is the normal case

	return s.forgetFile()
}

func (s *Store) forgetFile() error {
	err := os.Remove(s.path())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove login: %w", err)
	}

	return nil
}

func (s *Store) path() string { return filepath.Join(s.Dir, fileName) }

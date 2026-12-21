package rootcred

import (
	"errors"
	"fmt"

	"github.com/danieljoos/wincred"
)

const user = "rootsign"

func Load() ([]byte, error) {
	entry, err := wincred.GetGenericCredential(Target)
	if err != nil {
		if errors.Is(err, wincred.ErrElementNotFound) {
			return nil, ErrMissing
		}

		return nil, fmt.Errorf("read %s: %w", Target, err)
	}

	return entry.CredentialBlob, nil
}

func Store(key []byte) error {
	entry := wincred.NewGenericCredential(Target)
	entry.UserName = user
	entry.Persist = wincred.PersistLocalMachine
	entry.CredentialBlob = key

	err := entry.Write()
	if err != nil {
		return fmt.Errorf("write %s: %w", Target, err)
	}

	return nil
}

// Package hubkeys holds the hub public keys compiled into rtly.
package hubkeys

import (
	"errors"
	"fmt"

	"github.com/rattlery/core/hybrid"
	"golang.org/x/mod/sumdb/note"
)

// Set at link time with -X. Empty in a build without the hub keys.
//
//nolint:gochecknoglobals // link-time -X variables cannot be constants
var (
	HybridKeyText = ""
	NoteKeyText   = ""
)

var ErrNotSet = errors.New("the hub keys are not compiled into this build")

type Keys struct {
	Note   note.Verifier
	Hybrid hybrid.PublicKey
}

func Load() (Keys, error) {
	var keys Keys

	if HybridKeyText == "" || NoteKeyText == "" {
		return keys, ErrNotSet
	}

	err := keys.Hybrid.UnmarshalText([]byte(HybridKeyText))
	if err != nil {
		return keys, fmt.Errorf("hub hybrid key: %w", err)
	}

	keys.Note, err = note.NewVerifier(NoteKeyText)
	if err != nil {
		return keys, fmt.Errorf("hub log key: %w", err)
	}

	return keys, nil
}

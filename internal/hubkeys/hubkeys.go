// Package hubkeys holds the hub public keys compiled into rtly.
package hubkeys

import (
	_ "embed"
	"errors"
	"fmt"
	"strings"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/logcheck"
	"golang.org/x/mod/sumdb/note"
)

// The embedded hub public key is the default. A link-time -X overrides it.
// An empty NoteKeyText is derived from the hybrid key.
//
//nolint:gochecknoglobals // link-time -X variables cannot be constants
var (
	HybridKeyText = ""
	NoteKeyText   = ""
)

var ErrNotSet = errors.New("the hub keys are not compiled into this build")

// DeriveNoteKey builds the checkpoint verifier key from the Ed25519 half of the hybrid key.
func DeriveNoteKey(pub hybrid.PublicKey) (string, error) {
	text, err := logcheck.NoteKey(pub)
	if err != nil {
		return "", ErrNotSet
	}

	return text, nil
}

type Keys = logcheck.Keys

//go:embed hub.pub
var defaultHybrid string

func Load() (Keys, error) {
	var keys Keys

	text := strings.TrimSpace(HybridKeyText)
	if text == "" {
		text = strings.TrimSpace(defaultHybrid)
	}

	if text == "" {
		return keys, ErrNotSet
	}

	err := keys.Hybrid.UnmarshalText([]byte(text))
	if err != nil {
		return keys, fmt.Errorf("hub hybrid key: %w", err)
	}

	noteKey := NoteKeyText
	if noteKey == "" {
		noteKey, err = DeriveNoteKey(keys.Hybrid)
		if err != nil {
			return keys, err
		}
	}

	keys.Note, err = note.NewVerifier(noteKey)
	if err != nil {
		return keys, fmt.Errorf("hub log key: %w", err)
	}

	return keys, nil
}

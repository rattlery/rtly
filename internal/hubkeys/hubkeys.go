// Package hubkeys holds the hub public keys compiled into rtly.
package hubkeys

import (
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"github.com/rattlery/core/hybrid"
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

const (
	origin     = "rattlery.dev/log"
	algEd25519 = 1
)

var ErrNotSet = errors.New("the hub keys are not compiled into this build")

// DeriveNoteKey builds the checkpoint verifier key from the Ed25519 half of the hybrid key.
func DeriveNoteKey(pub hybrid.PublicKey) (string, error) {
	raw := pub.Bytes()
	if len(raw) < ed25519.PublicKeySize {
		return "", ErrNotSet
	}

	edPub := append([]byte{algEd25519}, raw[len(raw)-ed25519.PublicKeySize:]...)
	sum := sha256.Sum256(append([]byte(origin+"\n"), edPub...))

	return fmt.Sprintf(
		"%s+%08x+%s",
		origin,
		binary.BigEndian.Uint32(sum[:4]),
		base64.StdEncoding.EncodeToString(edPub),
	), nil
}

type Keys struct {
	Note   note.Verifier
	Hybrid hybrid.PublicKey
}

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

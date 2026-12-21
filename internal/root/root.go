// Package root reads and signs the root file, the one document that names the hub, re-check, release and witness keys.
package root

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/rattlery/core/hybrid"
)

const formatVersion = 1

//go:embed root.pub
var builtin string

// Builtin is the root key compiled into rtly.
func Builtin() (hybrid.PublicKey, error) {
	var key hybrid.PublicKey

	err := key.UnmarshalText([]byte(strings.TrimSpace(builtin)))
	if err != nil {
		return key, fmt.Errorf("built-in root key: %w", err)
	}

	return key, nil
}

var (
	ErrFormat    = errors.New("root file is not valid")
	ErrSignature = errors.New("root file signature is not valid")
)

type Keys struct {
	Keys []hybrid.PublicKey `json:"keys"`
}

type Hub struct {
	Origin string             `json:"origin"`
	Keys   []hybrid.PublicKey `json:"keys"`
}

type Witnesses struct {
	Keys     []string `json:"keys"`
	Required int      `json:"required"`
}

type Source struct {
	API    string `json:"api,omitempty"`
	Static string `json:"static"`
}

//nolint:govet // the field order is the wire order
type File struct {
	Format    int       `json:"format"`
	Hub       Hub       `json:"hub"`
	Recheck   Keys      `json:"recheck"`
	Release   Keys      `json:"release"`
	Witnesses Witnesses `json:"witnesses"`
	Sources   []Source  `json:"sources"`
}

func (f *File) validate() error {
	switch {
	case f.Format != formatVersion:
		return fmt.Errorf("%w: format %d", ErrFormat, f.Format)
	case f.Hub.Origin == "" || len(f.Hub.Keys) == 0:
		return fmt.Errorf("%w: no hub origin or key", ErrFormat)
	case len(f.Recheck.Keys) == 0:
		return fmt.Errorf("%w: no re-check key", ErrFormat)
	case f.Witnesses.Required < 0 || f.Witnesses.Required > len(f.Witnesses.Keys):
		return fmt.Errorf("%w: witness quorum", ErrFormat)
	case len(f.Sources) == 0:
		return fmt.Errorf("%w: no sources", ErrFormat)
	}

	for _, src := range f.Sources {
		if !src.secure() {
			return fmt.Errorf("%w: source %q", ErrFormat, src.Static)
		}
	}

	return nil
}

func (s Source) secure() bool {
	const https = "https://"

	return strings.HasPrefix(s.Static, https) && (s.API == "" || strings.HasPrefix(s.API, https))
}

// Sign returns the file as served: the document on one line, then the signature envelope.
func Sign(signer hybrid.Signer, file *File) ([]byte, error) {
	file.Format = formatVersion

	err := file.validate()
	if err != nil {
		return nil, err
	}

	msg, err := json.Marshal(file)
	if err != nil {
		return nil, fmt.Errorf("encode root file: %w", err)
	}

	env, err := hybrid.Seal(signer, hybrid.ContextTUF, msg)
	if err != nil {
		return nil, fmt.Errorf("sign root file: %w", err)
	}

	return append(append(msg, '\n'), append(env, '\n')...), nil
}

// Verify checks the signature against the built-in root key and returns the parsed file.
func Verify(data []byte, rootKey hybrid.PublicKey) (File, error) {
	msg, env, ok := bytes.Cut(bytes.TrimSuffix(data, []byte("\n")), []byte("\n"))
	if !ok {
		return File{}, fmt.Errorf("%w: no signature line", ErrFormat)
	}

	_, err := hybrid.Open(func(id string) (hybrid.PublicKey, bool) {
		return rootKey, id == rootKey.ID()
	}, hybrid.ContextTUF, msg, env)
	if err != nil {
		return File{}, fmt.Errorf("%w: %w", ErrSignature, err)
	}

	var file File

	dec := json.NewDecoder(bytes.NewReader(msg))
	dec.DisallowUnknownFields()

	err = dec.Decode(&file)
	if err != nil {
		return File{}, fmt.Errorf("%w: %w", ErrFormat, err)
	}

	err = file.validate()
	if err != nil {
		return File{}, err
	}

	return file, nil
}

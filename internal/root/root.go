// Package root reads and signs the root file, the one document that names the hub, re-check, release and witness keys.
package root //nolint:revive // one public struct for each object of the root file

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/witness"
)

const (
	formatVersion = 1
	minLines      = 2
)

//go:embed root.pub
var builtin string

//go:embed root.json
var live []byte

// Live is the signed root file as served when this rtly was built.
func Live() []byte { return bytes.Clone(live) }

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
	ErrRollback  = errors.New("root file is older than one already seen")
)

type Keys struct {
	Keys []hybrid.PublicKey `json:"keys"`
}

type Hub struct {
	Origin  string             `json:"origin"`
	Keys    []hybrid.PublicKey `json:"keys"`
	Retired []Retired          `json:"retired,omitempty"`
}

// Retired is a hub key that still verifies the log entries below an index.
type Retired struct {
	Key   hybrid.PublicKey `json:"key"`
	Below int64            `json:"below"`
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
	Version   int       `json:"version"`
	Root      Keys      `json:"root"`
	Hub       Hub       `json:"hub"`
	Recheck   Keys      `json:"recheck"`
	Release   Keys      `json:"release"`
	Witnesses Witnesses `json:"witnesses"`
	Sources   []Source  `json:"sources"`
}

func (f *File) validate() error {
	err := f.checkFields()
	if err != nil {
		return err
	}

	err = f.checkRoles()
	if err != nil {
		return err
	}

	for _, vkey := range f.Witnesses.Keys {
		_, err = witness.ParseKey(vkey)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrFormat, err)
		}
	}

	for _, src := range f.Sources {
		if !src.secure() {
			return fmt.Errorf("%w: source %q", ErrFormat, src.Static)
		}
	}

	return nil
}

func (f *File) checkFields() error {
	switch {
	case f.Format != formatVersion:
		return fmt.Errorf("%w: format %d", ErrFormat, f.Format)
	case f.Version < 1:
		return fmt.Errorf("%w: version %d", ErrFormat, f.Version)
	case len(f.Root.Keys) == 0:
		return fmt.Errorf("%w: no root key", ErrFormat)
	case f.Hub.Origin == "" || len(f.Hub.Keys) == 0:
		return fmt.Errorf("%w: no hub origin or key", ErrFormat)
	case len(f.Recheck.Keys) == 0:
		return fmt.Errorf("%w: no re-check key", ErrFormat)
	case f.Witnesses.Required < 0 || f.Witnesses.Required > len(f.Witnesses.Keys):
		return fmt.Errorf("%w: witness quorum", ErrFormat)
	case len(f.Sources) == 0:
		return fmt.Errorf("%w: no sources", ErrFormat)
	}

	return nil
}

func (f *File) checkRoles() error {
	roles := []struct {
		name string
		keys []hybrid.PublicKey
	}{
		{"root", f.Root.Keys},
		{"hub", slices.Clone(f.Hub.Keys)},
		{"recheck", f.Recheck.Keys},
		{"release", f.Release.Keys},
	}
	seen := map[string]string{}

	for _, old := range f.Hub.Retired {
		if old.Below < 1 {
			return fmt.Errorf("%w: a retired hub key with no limit", ErrFormat)
		}

		roles[1].keys = append(roles[1].keys, old.Key)
	}

	for _, role := range roles {
		for _, key := range role.keys {
			other, dup := seen[key.ID()]
			if dup && other == "root" && role.name == "release" {
				continue
			}

			if dup {
				return fmt.Errorf("%w: one key in the %s and %s roles", ErrFormat, other, role.name)
			}

			seen[key.ID()] = role.name
		}
	}

	return nil
}

func (s Source) secure() bool {
	const https = "https://"

	return strings.HasPrefix(s.Static, https) && (s.API == "" || strings.HasPrefix(s.API, https))
}

// Sign returns the file as served: the document on one line, then one signature envelope for each signer.
// A new root file needs the signature of the root key it replaces and of each key it names.
func Sign(signer hybrid.Signer, file *File, more ...hybrid.Signer) ([]byte, error) {
	file.Format = formatVersion

	err := file.validate()
	if err != nil {
		return nil, err
	}

	msg, err := json.Marshal(file)
	if err != nil {
		return nil, fmt.Errorf("encode root file: %w", err)
	}

	out := append(bytes.Clone(msg), '\n')

	for _, one := range append([]hybrid.Signer{signer}, more...) {
		env, err := hybrid.Seal(one, hybrid.ContextRoot, msg)
		if err != nil {
			return nil, fmt.Errorf("sign root file: %w", err)
		}

		out = append(append(out, env...), '\n')
	}

	return out, nil
}

// Verify checks a root file against the root keys already trusted and returns it.
// One trusted key must have signed it, and so must every root key it names.
// It refuses a version below minVersion.
func Verify(data []byte, trusted []hybrid.PublicKey, minVersion int) (File, error) {
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) < minLines {
		return File{}, fmt.Errorf("%w: no signature line", ErrFormat)
	}

	msg := []byte(lines[0])

	file, err := parse(msg)
	if err != nil {
		return File{}, err
	}

	known := map[string]hybrid.PublicKey{}

	for _, key := range append(slices.Clone(trusted), file.Root.Keys...) {
		known[key.ID()] = key
	}

	signed := map[string]bool{}

	for _, env := range lines[1:] {
		key, openErr := hybrid.Open(func(id string) (hybrid.PublicKey, bool) {
			key, ok := known[id]

			return key, ok
		}, hybrid.ContextRoot, msg, []byte(env))
		if openErr != nil {
			return File{}, fmt.Errorf("%w: %w", ErrSignature, openErr)
		}

		signed[key.ID()] = true
	}

	err = file.checkSigners(trusted, signed)
	if err != nil {
		return File{}, err
	}

	if file.Version < minVersion {
		return File{}, fmt.Errorf(
			"%w: version %d is below %d",
			ErrRollback,
			file.Version,
			minVersion,
		)
	}

	return file, nil
}

func (f *File) checkSigners(trusted []hybrid.PublicKey, signed map[string]bool) error {
	if !slices.ContainsFunc(trusted, func(key hybrid.PublicKey) bool { return signed[key.ID()] }) {
		return fmt.Errorf("%w: not signed by a trusted root key", ErrSignature)
	}

	for _, key := range f.Root.Keys {
		if !signed[key.ID()] {
			return fmt.Errorf("%w: not signed by its own root key", ErrSignature)
		}
	}

	return nil
}

func parse(msg []byte) (File, error) {
	var file File

	dec := json.NewDecoder(bytes.NewReader(msg))
	dec.DisallowUnknownFields()

	err := dec.Decode(&file)
	if err != nil {
		return File{}, fmt.Errorf("%w: %w", ErrFormat, err)
	}

	again, err := json.Marshal(&file)
	if err != nil || !bytes.Equal(again, msg) {
		return File{}, fmt.Errorf("%w: not in the canonical encoding", ErrFormat)
	}

	err = file.validate()
	if err != nil {
		return File{}, err
	}

	return file, nil
}

// Walk verifies a chain of root files from the trusted keys.
// Each file must be signed by the root keys of the one before.
func Walk(trusted []hybrid.PublicKey, minVersion int, files ...[]byte) (File, error) {
	var last File

	for _, data := range files {
		file, err := Verify(data, trusted, minVersion)
		if err != nil {
			return File{}, err
		}

		last, trusted, minVersion = file, file.Root.Keys, file.Version
	}

	return last, nil
}

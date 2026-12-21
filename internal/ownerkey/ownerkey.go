// Package ownerkey makes, stores and checks the optional publisher key of an owner.
package ownerkey

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/core/canon"
	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/manifest"
)

const (
	EnvKey    = "RTLY_KEY"
	head      = "rattlery publish\n"
	keyPerm   = 0o600
	dirPerm   = 0o700
	maxSource = 1 << 30

	createFlags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
)

var (
	ErrExists   = errors.New("a key file is already there")
	ErrNotFile  = errors.New("not a file")
	ErrManifest = errors.New("the archive's rattlery.json is refused")
)

type Archive struct {
	Name, Version, Sum string
}

func Message(name, version, sha256 string) []byte {
	return []byte(head + name + "\n" + version + "\n" + sha256 + "\n")
}

func Path() (string, error) {
	path := os.Getenv(EnvKey)
	if path != "" {
		return path, nil
	}

	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find the config folder: %w", err)
	}

	return filepath.Join(dir, "rtly", "owner.key"), nil
}

func Create(path string) (hybrid.PublicKey, error) {
	seed, signer, err := hybrid.Generate()
	if err != nil {
		return hybrid.PublicKey{}, fmt.Errorf("make key: %w", err)
	}

	text, err := hybrid.FormatKeyFile(seed)
	if err != nil {
		return hybrid.PublicKey{}, fmt.Errorf("format key: %w", err)
	}

	err = os.MkdirAll(filepath.Dir(path), dirPerm)
	if err != nil {
		return hybrid.PublicKey{}, fmt.Errorf("make key folder: %w", err)
	}

	file, err := os.OpenFile(path, createFlags, keyPerm) //nolint:gosec // user's path
	if errors.Is(err, os.ErrExist) {
		return hybrid.PublicKey{}, fmt.Errorf("%w: %s", ErrExists, path)
	}

	if err != nil {
		return hybrid.PublicKey{}, fmt.Errorf("write key: %w", err)
	}

	_, err = file.Write(text)

	return signer.Public(), errors.Join(wrap(err), wrap(file.Close()))
}

func wrap(err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("write key: %w", err)
}

//nolint:ireturn // the core signer is an interface
func Load(path string) (hybrid.Signer, error) {
	info, err := os.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("read key: %w: %s", ErrNotFile, path)
	}

	text, err := os.ReadFile(path) //nolint:gosec // the user chooses the key path
	if err != nil {
		return nil, fmt.Errorf("read key: %w", err)
	}

	signer, err := hybrid.ParseKeyFile(text)
	if err != nil {
		return nil, fmt.Errorf("read key %s: %w", path, err)
	}

	return signer, nil
}

func PublicText(key hybrid.PublicKey) (string, error) {
	text, err := key.MarshalText()
	if err != nil {
		return "", fmt.Errorf("key text: %w", err)
	}

	return string(text), nil
}

//nolint:nonamedreturns // names document the three results
func untar(packed []byte) (body []byte, sum string, err error) {
	zip, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, "", fmt.Errorf("open archive: %w", err)
	}

	body, err = io.ReadAll(io.LimitReader(zip, maxSource))
	if err != nil {
		return nil, "", fmt.Errorf("open archive: %w", err)
	}

	hash, _, err := archive.Validate(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return nil, "", fmt.Errorf("check archive: %w", err)
	}

	return body, strings.TrimPrefix(hash, "sha256:"), nil
}

func ArchiveSum(packed []byte) (string, error) {
	_, sum, err := untar(packed)

	return sum, err
}

func Inspect(packed []byte) (Archive, error) {
	body, sum, err := untar(packed)
	if err != nil {
		return Archive{}, err
	}

	reader := tar.NewReader(bytes.NewReader(body))

	for {
		entry, err := reader.Next()
		if err != nil {
			return Archive{}, fmt.Errorf("%w: it has no rattlery.json", ErrManifest)
		}

		if strings.TrimPrefix(entry.Name, "./") != "rattlery.json" {
			continue
		}

		raw, err := io.ReadAll(io.LimitReader(reader, manifest.MaxManifest+1))
		if err != nil {
			return Archive{}, fmt.Errorf("%w: %w", ErrManifest, err)
		}

		man, code := manifest.Parse(raw)
		if code != "" {
			return Archive{}, fmt.Errorf("%w: %w", ErrManifest, code)
		}

		return Archive{Name: man.Name, Version: man.Version, Sum: sum}, nil
	}
}

func Sign(signer hybrid.Signer, name, version, sha256 string) (string, error) {
	sig, err := hybrid.Sign(signer, hybrid.ContextStatement, Message(name, version, sha256))
	if err != nil {
		return "", fmt.Errorf("sign: %w", err)
	}

	return canon.EncodeBase64(sig), nil
}

func Verify(keyText, sigText, name, version, sha256 string) error {
	var key hybrid.PublicKey

	err := key.UnmarshalText([]byte(keyText))
	if err != nil {
		return fmt.Errorf("publisher key: %w", err)
	}

	sig, err := canon.DecodeBase64(sigText)
	if err != nil {
		return fmt.Errorf("publisher signature: %w", err)
	}

	err = hybrid.Verify(key, hybrid.ContextStatement, Message(name, version, sha256), sig)
	if err != nil {
		return fmt.Errorf("publisher signature: %w", err)
	}

	return nil
}

func KeyID(keyText string) (string, error) {
	var key hybrid.PublicKey

	err := key.UnmarshalText([]byte(keyText))
	if err != nil {
		return "", fmt.Errorf("publisher key: %w", err)
	}

	return key.ID(), nil
}

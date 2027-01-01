// Package ownerkey makes, stores and checks the optional publisher key of an owner.
package ownerkey

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/mldsa"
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
	"github.com/rattlery/core/publish"
)

const (
	EnvKey     = "RTLY_KEY"
	keyPerm    = 0o600
	dirPerm    = 0o700
	maxSource  = 1 << 30
	maxKeyFile = 16 << 10

	createFlags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
)

var (
	ErrExists   = errors.New("a key file is already there")
	ErrNotFile  = errors.New("not a file")
	ErrTooBig   = errors.New("file too big")
	ErrManifest = errors.New("the archive's rattlery.json is refused")
)

type Archive struct {
	Name, Version, Sum string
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

func readSmall(path string) ([]byte, error) {
	file, err := os.Open(path) //nolint:gosec // the user chooses the key path
	if err != nil {
		return nil, fmt.Errorf("read key: %w", err)
	}

	text, err := io.ReadAll(io.LimitReader(file, maxKeyFile+1))

	err = errors.Join(err, file.Close())
	if err != nil {
		return nil, fmt.Errorf("read key: %w", err)
	}

	if len(text) > maxKeyFile {
		return nil, fmt.Errorf("read key: %w: over %d bytes", ErrTooBig, maxKeyFile)
	}

	return text, nil
}

// IsSignatureFile reports whether the file holds what Sign makes.
func IsSignatureFile(path string) bool {
	raw, err := readSmall(path)
	if err != nil {
		return false
	}

	sig, err := canon.DecodeBase64(strings.TrimSpace(string(raw)))

	return err == nil && len(sig) == mldsa.MLDSA65SignatureSize+ed25519.SignatureSize
}

//nolint:ireturn // the core signer is an interface
func Load(path string) (hybrid.Signer, error) {
	info, err := os.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("read key: %w: %s", ErrNotFile, path)
	}

	text, err := readSmall(path)
	if err != nil {
		return nil, err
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

//nolint:nonamedreturns // names document the three results
func ArchiveSum(packed []byte) (sum string, size int64, err error) {
	body, sum, err := untar(packed)

	return sum, int64(len(body)), err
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

		if entry.Name != "rattlery.json" {
			continue
		}

		raw, err := io.ReadAll(io.LimitReader(reader, manifest.MaxManifest+1))
		if err != nil {
			return Archive{}, fmt.Errorf("%w: %w", ErrManifest, err)
		}

		man, code := manifest.Parse(raw)
		if code != "" {
			if code == manifest.CodeNotCanonical {
				return Archive{}, fmt.Errorf(
					"%w: %w. Make the archive again with rtly pack", ErrManifest, code)
			}

			return Archive{}, fmt.Errorf("%w: %w", ErrManifest, code)
		}

		return Archive{Name: man.Name, Version: man.Version, Sum: sum}, nil
	}
}

func Sign(signer hybrid.Signer, name, version, sum string, claims []byte) (string, error) {
	message, err := publish.ClaimsMessage(name, version, sum, publish.ClaimsHash(claims))
	if err != nil {
		return "", fmt.Errorf("sign: %w", err)
	}

	sig, err := hybrid.Sign(signer, hybrid.ContextStatement, message)
	if err != nil {
		return "", fmt.Errorf("sign: %w", err)
	}

	return canon.EncodeBase64(sig), nil
}

// SignChange builds the bytes the hub checks in internal/publish/keys.go.
func SignChange(signer hybrid.Signer, action, owner, keyID string, at int64) (string, error) {
	message := fmt.Appendf(nil, "rattlery key change\n%s\n%s\n%s\n%d\n", action, owner, keyID, at)

	sig, err := hybrid.Sign(signer, hybrid.ContextStatement, message)
	if err != nil {
		return "", fmt.Errorf("sign: %w", err)
	}

	return canon.EncodeBase64(sig), nil
}

type Form uint8

const (
	FormClaims Form = iota + 1
	FormLegacy
)

func Verify(keyText, sigText, name, version, sum, claimsSum string) (Form, error) {
	var key hybrid.PublicKey

	err := key.UnmarshalText([]byte(keyText))
	if err != nil {
		return 0, fmt.Errorf("publisher key: %w", err)
	}

	sig, err := canon.DecodeBase64(sigText)
	if err != nil {
		return 0, fmt.Errorf("publisher signature: %w", err)
	}

	err = publish.ErrInvalid

	if claimsSum != "" {
		message, claimsErr := publish.ClaimsMessage(name, version, sum, claimsSum)
		if claimsErr == nil {
			err = hybrid.Verify(key, hybrid.ContextStatement, message, sig)
			if err == nil {
				return FormClaims, nil
			}
		}
	}

	legacy, legacyErr := publish.LegacyMessage(name, version, sum)
	if legacyErr == nil {
		err = hybrid.Verify(key, hybrid.ContextStatement, legacy, sig)
		if err == nil {
			return FormLegacy, nil
		}
	}

	return 0, fmt.Errorf("publisher signature: %w", err)
}

func KeyID(keyText string) (string, error) {
	var key hybrid.PublicKey

	err := key.UnmarshalText([]byte(keyText))
	if err != nil {
		return "", fmt.Errorf("publisher key: %w", err)
	}

	return key.ID(), nil
}

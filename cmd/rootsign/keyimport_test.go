package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/rtly/internal/root"
)

var errVault = errors.New("vault failure")

type keyPair struct {
	pub  hybrid.PublicKey
	path string
}

func writeKeyPair(t *testing.T, dir string) keyPair {
	t.Helper()

	seed, signer, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	text, err := hybrid.FormatKeyFile(seed)
	if err != nil {
		t.Fatal(err)
	}

	keyPath := filepath.Join(dir, "k.key")

	err = os.WriteFile(keyPath, text, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	pub, err := signer.Public().MarshalText()
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(dir, "k.pub"), pub, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	return keyPair{pub: signer.Public(), path: keyPath}
}

func TestKeyImportRefusesAKeyThatIsNotTheBuiltInRoot(t *testing.T) {
	t.Parallel()

	keyPath := writeKeyPair(t, t.TempDir()).path

	builtin, err := root.Builtin()
	if err != nil {
		t.Fatal(err)
	}

	saved := false
	store := vault{
		load: func() ([]byte, error) { return nil, errVault },
		save: func([]byte) error {
			saved = true

			return nil
		},
	}

	err = keyImport([]string{keyPath}, store, builtin)
	if !errors.Is(err, errNotRoot) || saved {
		t.Fatalf("got %v, saved %v", err, saved)
	}
}

func TestKeyImportStoresAKeyThatMatchesItsPublicKeyAndTheRoot(t *testing.T) {
	t.Parallel()

	pair := writeKeyPair(t, t.TempDir())
	signer, keyPath := pair.pub, pair.path

	var got []byte

	store := vault{
		load: nil,
		save: func(key []byte) error {
			got = key

			return nil
		},
	}

	err := keyImport([]string{keyPath}, store, signer)
	if err != nil {
		t.Fatal(err)
	}

	want, err := readFile(keyPath)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("stored key differs: %v", err)
	}
}

func TestKeyImportRefusesAPublicKeyFileOfAnotherKey(t *testing.T) {
	t.Parallel()

	pair := writeKeyPair(t, t.TempDir())
	signer, keyPath := pair.pub, pair.path
	otherPath := writeKeyPair(t, t.TempDir()).path
	store := vault{load: nil, save: func([]byte) error { return nil }}

	err := keyImport(
		[]string{"-pub", filepath.Join(filepath.Dir(otherPath), "k.pub"), keyPath},
		store,
		signer,
	)
	if !errors.Is(err, errNotRoot) {
		t.Fatalf("got %v", err)
	}
}

func TestKeyImportNeedsOneKeyFile(t *testing.T) {
	t.Parallel()

	err := dispatch([]string{"key-import"}, vault{load: nil, save: nil})
	if !errors.Is(err, errUsage) {
		t.Fatalf("got %v", err)
	}
}

func TestStoredSignerMustBeTheBuiltInRoot(t *testing.T) {
	t.Parallel()

	pair := writeKeyPair(t, t.TempDir())
	signer, keyPath := pair.pub, pair.path

	seed, err := readFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}

	builtin, err := root.Builtin()
	if err != nil {
		t.Fatal(err)
	}

	store := vault{load: func() ([]byte, error) { return seed, nil }, save: nil}

	_, err = storedSigner(store, builtin)
	if !errors.Is(err, errNotRoot) {
		t.Fatalf("got %v", err)
	}

	_, err = storedSigner(store, signer)
	if err != nil {
		t.Fatal(err)
	}
}

func TestReadSignersReportsAMissingStoredKey(t *testing.T) {
	t.Parallel()

	builtin, err := root.Builtin()
	if err != nil {
		t.Fatal(err)
	}

	store := vault{load: func() ([]byte, error) { return nil, errVault }, save: nil}

	_, err = readSigners("", builtin, store)
	if !errors.Is(err, errVault) {
		t.Fatalf("got %v", err)
	}
}

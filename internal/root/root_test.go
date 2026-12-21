package root_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/rtly/internal/root"
)

//nolint:ireturn // test helper
func sample(t *testing.T) (root.File, hybrid.Signer) {
	t.Helper()

	_, signer, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	return root.File{
		Hub:       root.Hub{Origin: "rattlery.dev/log", Keys: []hybrid.PublicKey{signer.Public()}},
		Recheck:   root.Keys{Keys: []hybrid.PublicKey{signer.Public()}},
		Release:   root.Keys{Keys: []hybrid.PublicKey{}},
		Witnesses: root.Witnesses{Keys: []string{"w+1+a"}, Required: 0},
		Sources:   []root.Source{{API: "https://api.example", Static: "https://files.example"}},
		Format:    1,
	}, signer
}

func TestSignedFileVerifies(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)

	data, err := root.Sign(signer, &file)
	if err != nil {
		t.Fatal(err)
	}

	got, err := root.Verify(data, signer.Public())
	if err != nil {
		t.Fatal(err)
	}

	if got.Hub.Origin != file.Hub.Origin || got.Sources[0].Static != "https://files.example" {
		t.Fatalf("got %+v", got)
	}
}

func TestTamperedFileIsRefused(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)

	data, err := root.Sign(signer, &file)
	if err != nil {
		t.Fatal(err)
	}

	forged := bytes.Replace(data, []byte("files.example"), []byte("files.evil"), 1)

	_, err = root.Verify(forged, signer.Public())
	if !errors.Is(err, root.ErrSignature) {
		t.Fatalf("got %v", err)
	}
}

func TestOtherRootKeyIsRefused(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)

	data, err := root.Sign(signer, &file)
	if err != nil {
		t.Fatal(err)
	}

	_, other, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	_, err = root.Verify(data, other.Public())
	if !errors.Is(err, root.ErrSignature) {
		t.Fatalf("got %v", err)
	}
}

func TestSignRefusesAFileWithoutSources(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)
	file.Sources = nil

	_, err := root.Sign(signer, &file)
	if !errors.Is(err, root.ErrFormat) {
		t.Fatalf("got %v", err)
	}
}

func TestInsecureSourceIsRefused(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)
	file.Sources = []root.Source{{API: "", Static: "http://files.example"}}

	_, err := root.Sign(signer, &file)
	if !errors.Is(err, root.ErrFormat) {
		t.Fatalf("got %v", err)
	}
}

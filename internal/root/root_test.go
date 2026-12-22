package root_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/rtly/internal/root"
)

const cosigType = 0x04

//nolint:ireturn // test helper
func newSigner(t *testing.T) hybrid.Signer {
	t.Helper()

	_, signer, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	return signer
}

func witnessKey(t *testing.T) string {
	t.Helper()

	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256(append([]byte("w\n\x04"), pub...))

	return "w+" + hex.EncodeToString(
		sum[:4],
	) + "+" + base64.StdEncoding.EncodeToString(
		append([]byte{cosigType}, pub...),
	)
}

//nolint:ireturn // test helper
func sample(t *testing.T) (root.File, hybrid.Signer) {
	t.Helper()

	rootKey, hub, checker := newSigner(t), newSigner(t), newSigner(t)

	return root.File{
		Format:  1,
		Version: 1,
		Root:    root.Keys{Keys: []hybrid.PublicKey{rootKey.Public()}},
		Hub: root.Hub{
			Origin:  "rattlery.dev/log",
			Keys:    []hybrid.PublicKey{hub.Public()},
			Retired: nil,
		},
		Recheck:   root.Keys{Keys: []hybrid.PublicKey{checker.Public()}},
		Release:   root.Keys{Keys: []hybrid.PublicKey{}},
		Witnesses: root.Witnesses{Keys: []string{witnessKey(t)}, Required: 0},
		Sources:   []root.Source{{API: "https://api.example", Static: "https://files.example"}},
	}, rootKey
}

func trust(signer hybrid.Signer) []hybrid.PublicKey {
	return []hybrid.PublicKey{signer.Public()}
}

func TestSignedFileVerifies(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)

	data, err := root.Sign(signer, &file)
	if err != nil {
		t.Fatal(err)
	}

	got, err := root.Verify(data, trust(signer), 1)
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

	_, err = root.Verify(forged, trust(signer), 1)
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

	_, err = root.Verify(data, trust(newSigner(t)), 1)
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

func TestLowerVersionIsRefusedAsARollback(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)
	file.Version = 2

	data, err := root.Sign(signer, &file)
	if err != nil {
		t.Fatal(err)
	}

	_, err = root.Verify(data, trust(signer), 3)
	if !errors.Is(err, root.ErrRollback) {
		t.Fatalf("got %v", err)
	}

	_, err = root.Verify(data, trust(signer), 2)
	if err != nil {
		t.Fatal(err)
	}
}

func TestVersionBelowOneIsRefused(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)
	file.Version = 0

	_, err := root.Sign(signer, &file)
	if !errors.Is(err, root.ErrFormat) {
		t.Fatalf("got %v", err)
	}
}

//nolint:ireturn,nonamedreturns // test helper, the names say which key is which
func successor(t *testing.T) (file root.File, oldRoot, newRoot hybrid.Signer) {
	t.Helper()

	file, oldRoot = sample(t)
	newRoot = newSigner(t)
	file.Version = 2
	file.Root = root.Keys{Keys: []hybrid.PublicKey{newRoot.Public()}}

	return file, oldRoot, newRoot
}

func TestNewRootNeedsBothSignatures(t *testing.T) {
	t.Parallel()

	file, oldRoot, newRoot := successor(t)

	both, err := root.Sign(oldRoot, &file, newRoot)
	if err != nil {
		t.Fatal(err)
	}

	got, err := root.Verify(both, trust(oldRoot), 1)
	if err != nil || got.Version != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}

	onlyOld, err := root.Sign(oldRoot, &file)
	if err != nil {
		t.Fatal(err)
	}

	_, err = root.Verify(onlyOld, trust(oldRoot), 1)
	if !errors.Is(err, root.ErrSignature) {
		t.Fatalf("signed by the old root only: %v", err)
	}

	onlyNew, err := root.Sign(newRoot, &file)
	if err != nil {
		t.Fatal(err)
	}

	_, err = root.Verify(onlyNew, trust(oldRoot), 1)
	if !errors.Is(err, root.ErrSignature) {
		t.Fatalf("signed by the new root only: %v", err)
	}
}

func TestWalkFollowsTheRootChain(t *testing.T) {
	t.Parallel()

	first, oldRoot := sample(t)

	data1, err := root.Sign(oldRoot, &first)
	if err != nil {
		t.Fatal(err)
	}

	second := first
	next := newSigner(t)
	second.Version = 2
	second.Root = root.Keys{Keys: []hybrid.PublicKey{next.Public()}}

	data2, err := root.Sign(oldRoot, &second, next)
	if err != nil {
		t.Fatal(err)
	}

	got, err := root.Walk(trust(oldRoot), 1, data1, data2)
	if err != nil || got.Version != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}

	_, err = root.Walk(trust(oldRoot), 1, data2, data1)
	if err == nil {
		t.Fatal("a chain that goes back was accepted")
	}
}

func TestOneKeyInTwoRolesIsRefused(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)
	file.Recheck.Keys = file.Hub.Keys

	_, err := root.Sign(signer, &file)
	if !errors.Is(err, root.ErrFormat) {
		t.Fatalf("got %v", err)
	}
}

func TestRoleKeyEqualToARootKeyIsRefused(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)
	file.Hub.Keys = file.Root.Keys

	_, err := root.Sign(signer, &file)
	if !errors.Is(err, root.ErrFormat) {
		t.Fatalf("got %v", err)
	}
}

func TestV2ReleaseKeyIsTheRootKeyAndChainsFromV1(t *testing.T) {
	t.Parallel()

	first, rootKey := sample(t)

	data1, err := root.Sign(rootKey, &first)
	if err != nil {
		t.Fatal(err)
	}

	second := first
	second.Version = 2
	second.Release = root.Keys{Keys: second.Root.Keys}
	second.Witnesses.Required = 1

	data2, err := root.Sign(rootKey, &second)
	if err != nil {
		t.Fatal(err)
	}

	got, err := root.Walk(trust(rootKey), 1, data1, data2)
	if err != nil || got.Version != 2 || got.Witnesses.Required != 1 ||
		got.Release.Keys[0].ID() != rootKey.Public().ID() {
		t.Fatalf("got %+v, %v", got, err)
	}

	_, err = root.Verify(data2, trust(newSigner(t)), 1)
	if !errors.Is(err, root.ErrSignature) {
		t.Fatalf("signed by another root: %v", err)
	}
}

func TestRecheckKeyEqualToARootKeyIsRefused(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)
	file.Recheck.Keys = file.Root.Keys

	_, err := root.Sign(signer, &file)
	if !errors.Is(err, root.ErrFormat) {
		t.Fatalf("got %v", err)
	}
}

func TestBadWitnessKeyIsRefused(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)
	file.Witnesses.Keys = []string{"w+1+a"}

	_, err := root.Sign(signer, &file)
	if !errors.Is(err, root.ErrFormat) {
		t.Fatalf("got %v", err)
	}
}

func TestFileSignedUnderAnotherContextIsRefused(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)

	data, err := root.Sign(signer, &file)
	if err != nil {
		t.Fatal(err)
	}

	msg, _, _ := strings.Cut(string(data), "\n")

	env, err := hybrid.Seal(signer, hybrid.ContextTUF, []byte(msg))
	if err != nil {
		t.Fatal(err)
	}

	_, err = root.Verify([]byte(msg+"\n"+string(env)+"\n"), trust(signer), 1)
	if !errors.Is(err, root.ErrSignature) {
		t.Fatalf("got %v", err)
	}
}

func TestSignedButNotCanonicalIsRefused(t *testing.T) {
	t.Parallel()

	file, signer := sample(t)

	data, err := root.Sign(signer, &file)
	if err != nil {
		t.Fatal(err)
	}

	msg, _, _ := strings.Cut(string(data), "\n")
	spaced := strings.Replace(msg, "\"format\":1,", "\"format\": 1,", 1)
	doubled := strings.Replace(msg, "\"version\":1,", "\"version\":1,\"version\":1,", 1)

	for name, variant := range map[string]string{"spaced": spaced, "duplicate field": doubled} {
		env, err := hybrid.Seal(signer, hybrid.ContextRoot, []byte(variant))
		if err != nil {
			t.Fatal(err)
		}

		_, err = root.Verify([]byte(variant+"\n"+string(env)+"\n"), trust(signer), 1)
		if !errors.Is(err, root.ErrFormat) {
			t.Fatalf("%s: got %v", name, err)
		}
	}
}

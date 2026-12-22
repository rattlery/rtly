package ownerkey_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/core/canon"
	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/publish"
	"github.com/rattlery/rtly/internal/ownerkey"
)

const sum = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestCreateNeverOverwrites(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "k", "owner.key")

	_, err := ownerkey.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	_, err = ownerkey.Create(path)
	if err == nil {
		t.Fatal("a second key overwrote the first")
	}
}

func TestSignThenVerify(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "k", "owner.key")

	pub, err := ownerkey.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	signer, err := ownerkey.Load(path)
	if err != nil {
		t.Fatal(err)
	}

	text, err := ownerkey.PublicText(pub)
	if err != nil {
		t.Fatal(err)
	}

	claims := []byte("{}")
	claimsSum := publish.ClaimsHash(claims)

	sig, err := ownerkey.Sign(signer, "acme/geo", "1.0.0", sum, claims)
	if err != nil {
		t.Fatal(err)
	}

	form, err := ownerkey.Verify(text, sig, "acme/geo", "1.0.0", sum, claimsSum)
	if err != nil || form != ownerkey.FormClaims {
		t.Fatalf("form %d, err %v", form, err)
	}

	_, err = ownerkey.Verify(text, sig, "acme/geo", "1.0.1", sum, claimsSum)
	if err == nil {
		t.Fatal("a signature held for another version")
	}

	_, err = ownerkey.Verify(text, sig, "acme/geo", "1.0.0", sum, publish.ClaimsHash([]byte("{ }")))
	if err == nil {
		t.Fatal("a signature held for other claims")
	}

	_, err = ownerkey.Verify(text, sig, "acme/geo", "1.0.0", sum, "")
	if err == nil {
		t.Fatal("a form 2 signature held without claims")
	}
}

func TestAFormOneSignatureStillVerifies(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "k", "owner.key")

	pub, err := ownerkey.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	signer, err := ownerkey.Load(path)
	if err != nil {
		t.Fatal(err)
	}

	text, err := ownerkey.PublicText(pub)
	if err != nil {
		t.Fatal(err)
	}

	legacy, err := publish.LegacyMessage("acme/geo", "1.0.0", sum)
	if err != nil {
		t.Fatal(err)
	}

	old, err := hybrid.Sign(signer, hybrid.ContextStatement, legacy)
	if err != nil {
		t.Fatal(err)
	}

	form, err := ownerkey.Verify(
		text, canon.EncodeBase64(old), "acme/geo", "1.0.0", sum, publish.ClaimsHash([]byte("{}")),
	)
	if err != nil || form != ownerkey.FormLegacy {
		t.Fatalf("a form 1 signature: form %d, err %v", form, err)
	}
}

func TestLoadRefusesAHugeKeyFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "big.key")

	err := os.WriteFile(path, bytes.Repeat([]byte("a"), 1<<20), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = ownerkey.Load(path)
	if !errors.Is(err, ownerkey.ErrTooBig) {
		t.Errorf("got %v", err)
	}
}

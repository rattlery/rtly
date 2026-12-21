package ownerkey_test

import (
	"path/filepath"
	"testing"

	"github.com/rattlery/core/canon"
	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/publish"
	"github.com/rattlery/rtly/internal/ownerkey"
)

const sum = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestSignThenVerify(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "k", "owner.key")

	pub, err := ownerkey.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	_, err = ownerkey.Create(path)
	if err == nil {
		t.Fatal("a second key overwrote the first")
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

	err = ownerkey.Verify(text, sig, "acme/geo", "1.0.0", sum, claimsSum)
	if err != nil {
		t.Fatal(err)
	}

	err = ownerkey.Verify(text, sig, "acme/geo", "1.0.1", sum, claimsSum)
	if err == nil {
		t.Fatal("a signature held for another version")
	}

	err = ownerkey.Verify(text, sig, "acme/geo", "1.0.0", sum, publish.ClaimsHash([]byte("{ }")))
	if err == nil {
		t.Fatal("a signature held for other claims")
	}

	err = ownerkey.Verify(text, sig, "acme/geo", "1.0.0", sum, "")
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

	err = ownerkey.Verify(
		text, canon.EncodeBase64(old), "acme/geo", "1.0.0", sum, publish.ClaimsHash([]byte("{}")),
	)
	if err != nil {
		t.Fatalf("a form 1 signature is refused: %v", err)
	}
}

package ownerkey_test

import (
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/ownerkey"
)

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

	sig, err := ownerkey.Sign(signer, "acme/geo", "1.0.0", "abc")
	if err != nil {
		t.Fatal(err)
	}

	err = ownerkey.Verify(text, sig, "acme/geo", "1.0.0", "abc")
	if err != nil {
		t.Fatal(err)
	}

	err = ownerkey.Verify(text, sig, "acme/geo", "1.0.1", "abc")
	if err == nil {
		t.Fatal("a signature held for another version")
	}
}

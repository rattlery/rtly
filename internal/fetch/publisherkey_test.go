package fetch_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/canon"
	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/publish"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/ownerkey"
)

const (
	keyOwner = "acme"
	keyPkg   = "geo"
	keyName  = keyOwner + "/" + keyPkg
	keySum   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func ruleHub(t *testing.T, body string) *fetch.Client {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		_, err := resp.Write([]byte(body))
		if err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)

	client, err := fetch.New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	client.HTTP = srv.Client()

	return client
}

func entryOf() fetch.Entry {
	return fetch.Entry{
		Size: 0, Kind: "publish", Name: keyName, Version: v100, SHA256: keySum,
		ClaimsSHA256: "", Time: "", PublisherKey: "", PublisherSig: "",
		Publisher: fetch.Publisher{GitHub: "", CI: "", Ref: "", SHA: "", Import: ""},
	}
}

func signedEntry(t *testing.T) fetch.Entry {
	t.Helper()

	path := filepath.Join(t.TempDir(), "owner.key")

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

	sig, err := ownerkey.Sign(signer, keyName, v100, keySum, claims)
	if err != nil {
		t.Fatal(err)
	}

	entry := entryOf()
	entry.PublisherKey, entry.PublisherSig = text, sig
	entry.ClaimsSHA256 = publish.ClaimsHash(claims)

	return entry
}

func TestARevokedPublisherKeyIsRefusedFromItsEntry(t *testing.T) {
	t.Parallel()

	signed := signedEntry(t)

	keyID, err := ownerkey.KeyID(signed.PublisherKey)
	if err != nil {
		t.Fatal(err)
	}

	spec := fetch.Spec{Owner: keyOwner, Name: keyPkg, Version: v100}
	hub := ruleHub(
		t,
		`{"key_required":true,"key_required_from":1,"revoked_keys":[{"key_id":"`+keyID+`","from":6}]}`,
	)

	for index, fails := range map[int64]bool{5: false, 6: true, 9: true} {
		want := &fetch.Want{Spec: spec, Version: v100, SHA256: keySum, Size: 0, Index: index}

		err = hub.PublisherCheck(context.Background(), &signed, want)
		if (err != nil) != fails || (err != nil && !errors.Is(err, fetch.ErrVerify)) {
			t.Errorf("index %d: %v", index, err)
		}
	}
}

func TestPublisherKeyIsCheckedWhenRequired(t *testing.T) {
	t.Parallel()

	spec := fetch.Spec{Owner: keyOwner, Name: keyPkg, Version: v100}
	rule := ruleHub(t, `{"key_required":true,"key_required_from":3}`)
	signed := signedEntry(t)
	forged := signed
	forged.Version = "1.0.1"

	cases := []struct {
		entry fetch.Entry
		index int64
		fails bool
	}{
		{signed, 5, false},
		{entryOf(), 5, true},
		{entryOf(), 2, false},
		{forged, 5, true},
		{forged, 2, true},
	}

	for _, tc := range cases {
		want := &fetch.Want{Spec: spec, Version: v100, SHA256: keySum, Size: 0, Index: tc.index}

		err := rule.PublisherCheck(context.Background(), &tc.entry, want)
		if (err != nil) != tc.fails || (err != nil && !errors.Is(err, fetch.ErrVerify)) {
			t.Errorf("index %d: %v", tc.index, err)
		}
	}
}

func legacyEntry(t *testing.T) fetch.Entry {
	t.Helper()

	path := filepath.Join(t.TempDir(), "owner.key")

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

	message, err := publish.LegacyMessage(keyName, v100, keySum)
	if err != nil {
		t.Fatal(err)
	}

	sig, err := hybrid.Sign(signer, hybrid.ContextStatement, message)
	if err != nil {
		t.Fatal(err)
	}

	entry := entryOf()
	entry.PublisherKey, entry.PublisherSig = text, canon.EncodeBase64(sig)
	entry.ClaimsSHA256 = publish.ClaimsHash([]byte("{}"))

	return entry
}

func TestALegacyOwnerSignatureIsAcceptedWithOneNote(t *testing.T) {
	t.Parallel()

	spec := fetch.Spec{Owner: keyOwner, Name: keyPkg, Version: v100}
	want := &fetch.Want{Spec: spec, Version: v100, SHA256: keySum, Size: 0, Index: 5}

	for name, item := range map[string]struct {
		entry fetch.Entry
		note  bool
	}{
		"legacy": {legacyEntry(t), true},
		"claims": {signedEntry(t), false},
	} {
		var notes bytes.Buffer

		rule := ruleHub(t, `{"key_required":true,"key_required_from":3}`)
		rule.Notes = &notes

		err := rule.PublisherCheck(context.Background(), &item.entry, want)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		got := strings.Count(notes.String(), "does not cover its claims")
		if (got == 1) != item.note || got > 1 {
			t.Errorf("%s: notes %q", name, notes.String())
		}
	}
}

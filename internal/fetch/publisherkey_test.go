package fetch_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/rattlery/core/publish"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/ownerkey"
)

const (
	keyName = "acme/geo"
	keySum  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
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

func entryOf(version string) fetch.Entry {
	return fetch.Entry{
		Size: 0, Kind: "publish", Name: keyName, Version: version, SHA256: keySum,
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

	entry := entryOf(v100)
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

	spec := fetch.Spec{Owner: "acme", Name: "geo", Version: v100}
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

	spec := fetch.Spec{Owner: "acme", Name: "geo", Version: v100}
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
		{entryOf(v100), 5, true},
		{entryOf(v100), 2, false},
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

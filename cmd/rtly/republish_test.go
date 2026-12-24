package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net/http"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
)

func TestAlreadyPublishedComparesTheArchiveDigest(t *testing.T) {
	t.Parallel()

	tarball := fetchtest.TarWith(t, "module a\n")
	data := zipped(t, tarball)
	live := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Now(), Claims: provedClaims, Data: tarball},
	})
	deps := env{
		stdin:      nil,
		stdout:     nil,
		errlog:     nil,
		progress:   nil,
		client:     &hub.Client{Base: live.Server.URL, HTTP: nil},
		canPublish: true,
	}
	exists := &hub.RefusedError{Status: http.StatusConflict, Code: codeVersionExists, Message: "x"}

	if !alreadyPublished(context.Background(), deps, libName, ver100, data, exists) {
		t.Error("the same archive was not seen as published")
	}

	other := bytes.Repeat([]byte("x"), sha256.Size)
	if alreadyPublished(context.Background(), deps, libName, ver100, other, exists) {
		t.Error("a different archive was treated as published")
	}

	denied := &hub.RefusedError{Status: http.StatusConflict, Code: "OTHER", Message: "x"}
	if alreadyPublished(context.Background(), deps, libName, ver100, data, denied) {
		t.Error("another refusal was treated as published")
	}
}

package mcp_test

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/rattlery/rtly/internal/lock"
)

func TestALockedNestedNameIsNotAskedAboutAsAFolder(t *testing.T) {
	const locked = "gitlab.com/group/sub/hex"

	var asked atomic.Int32

	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v0/address" {
			asked.Add(1)
		}

		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(site.Close)

	t.Chdir(t.TempDir())

	err := lock.Write(".", lock.File{Packages: []lock.Package{{
		Name: locked, Version: v100, SHA256: "a", Publisher: "", Index: 1, Direct: true,
	}}})
	if err != nil {
		t.Fatal(err)
	}

	session := start(t, newServer(site.URL, nil))

	call(t, session, "inspect", map[string]any{nameKey: locked})

	if got := asked.Load(); got != 0 {
		t.Errorf("a locked name: asked %d times", got)
	}

	call(t, session, "inspect", map[string]any{nameKey: "gitlab.com/group/sub/other"})

	if asked.Load() == 0 {
		t.Error("an unlocked name was not asked about, so the test proves nothing")
	}
}

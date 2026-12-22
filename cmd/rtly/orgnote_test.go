package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/zalando/go-keyring"
)

//nolint:paralleltest // the keyring mock is process-wide
func TestOrgNoteIsSilentForYourOwnLogin(t *testing.T) {
	keyring.MockInit()

	store := &keep.Store{Hub: "https://note.test", Dir: t.TempDir()}

	var out bytes.Buffer

	deps := env{
		stdin: nil, stdout: &out, errlog: nil, progress: nil,
		client: &hub.Client{Base: store.Hub, HTTP: nil}, canPublish: false,
	}

	orgNote(deps, "acme/gizmos")

	if !strings.Contains(out.String(), "rtly init --ci") || strings.Count(out.String(), "\n") != 1 {
		t.Errorf("out %q", out.String())
	}

	err := store.Save(keep.Entry{Pass: "p1", Login: "Acme"})
	if err != nil {
		t.Fatal(err)
	}

	out.Reset()
	orgNote(deps, "acme/gizmos")

	if out.Len() != 0 {
		t.Errorf("out %q", out.String())
	}
}

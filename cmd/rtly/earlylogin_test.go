package main

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/zalando/go-keyring"
)

func TestPublishChecksTheOwnerBeforeTheBuild(t *testing.T) {
	keyring.MockInit()
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")
	t.Chdir(t.TempDir())
	writeFile(t, "lib.rt", "a")

	_, err := initman.Write(t.Context(), ".", &initman.Options{
		Name: "acme/gizmos", Version: ver100, Description: "Widgets", License: "Apache-2.0",
		Toolchain: "sha256:3a69602cbbcfee15125c1b9cb9fac5641c5845fc4d87d48b7c32155366984bc9",
		Host:      "", CI: false, Prebuilt: false, Keywords: nil,
	})
	if err != nil {
		t.Fatal(err)
	}

	store := &keep.Store{Hub: "https://early.test", Dir: t.TempDir()}

	err = store.Save(keep.Entry{Pass: "p1", Login: "someone"})
	if err != nil {
		t.Fatal(err)
	}

	deps := env{
		stdin: nil, stdout: io.Discard, errlog: nil, progress: nil,
		client: &hub.Client{Base: store.Hub, HTTP: nil}, canPublish: true,
	}

	err = publishCmd(context.Background(), deps, []string{"--yes"})
	if !errors.Is(err, errOrg) {
		t.Errorf("err %v", err)
	}
}

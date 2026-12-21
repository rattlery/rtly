package main

import (
	"errors"
	"net/http"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/zalando/go-keyring"
)

func TestDropRevokedClearsTheSavedLogin(t *testing.T) {
	keyring.MockInit()
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	store := &keep.Store{Hub: "https://hub.test", Dir: t.TempDir()}

	err := store.Save(keep.Entry{Pass: "p1", Login: "ann"})
	if err != nil {
		t.Fatal(err)
	}

	got := dropRevoked(
		cmdYank,
		store,
		&hub.RefusedError{Status: http.StatusUnauthorized, Message: "no", Code: ""},
	)
	if !errors.Is(got, errRevoked) {
		t.Fatalf("got %v", got)
	}

	if got.Error() != "Your saved login was revoked or has expired. Run rtly login --remember again." {
		t.Errorf("message %q", got)
	}

	_, ok := store.Load()
	if ok {
		t.Error("the saved login is still there")
	}

	if exitCode(got, 1) != exitRefused {
		t.Error("not the refused exit code")
	}
}

func TestDropRevokedLeavesOtherRefusals(t *testing.T) {
	keyring.MockInit()
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	store := &keep.Store{Hub: "https://hub.test", Dir: t.TempDir()}

	err := store.Save(keep.Entry{Pass: "p1", Login: "ann"})
	if err != nil {
		t.Fatal(err)
	}

	forbidden := &hub.RefusedError{Status: http.StatusForbidden, Message: "no", Code: ""}
	if !errors.Is(dropRevoked(cmdYank, store, forbidden), forbidden) {
		t.Error("a 403 was rewritten")
	}

	_, ok := store.Load()
	if !ok {
		t.Error("a 403 cleared the saved login")
	}

	bare := &keep.Store{Hub: "https://other.test", Dir: t.TempDir()}
	unauth := &hub.RefusedError{Status: http.StatusUnauthorized, Message: "no", Code: ""}

	if !errors.Is(dropRevoked(cmdYank, bare, unauth), unauth) {
		t.Error("a 401 with no saved login was rewritten")
	}
}

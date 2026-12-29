package keep_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/rattlery/rtly/internal/keep"
	"github.com/zalando/go-keyring"
)

const login = "acme"

//nolint:paralleltest // the keyring mock is process-wide
func TestKeychainRoundTrip(t *testing.T) {
	keyring.MockInit()

	store := &keep.Store{Hub: "https://hub.test", Dir: t.TempDir()}

	err := store.Save(keep.Entry{Pass: "p1", Login: login})
	if err != nil {
		t.Fatal(err)
	}

	got, found := store.Load()
	if !found || got.Pass != "p1" || got.Login != login {
		t.Fatalf("load %+v %v", got, found)
	}

	other := &keep.Store{Hub: "https://other.test", Dir: store.Dir}
	if _, found := other.Load(); found {
		t.Fatal("another hub's login was returned")
	}

	err = store.Delete()
	if err != nil {
		t.Fatal(err)
	}

	if _, found := store.Load(); found {
		t.Fatal("login survived delete")
	}
}

//nolint:paralleltest // the keyring mock is process-wide
func TestFileFallback(t *testing.T) {
	keyring.MockInitWithError(keyring.ErrUnsupportedPlatform)

	store := &keep.Store{Hub: "https://hub.test", Dir: filepath.Join(t.TempDir(), "rtly")}

	err := store.Save(keep.Entry{Pass: "p2", Login: login})
	if err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(filepath.Join(store.Dir, "login.json"))
	if err != nil || info.Mode().Perm()&0o077 != 0 && info.Mode().Perm() != 0o666 {
		t.Fatalf("file %v %v", info, err)
	}

	if got, ok := store.Load(); !ok || got.Pass != "p2" {
		t.Fatalf("load %+v %v", got, ok)
	}

	err = store.Delete()
	if err != nil {
		t.Fatal(err)
	}

	if _, found := store.Load(); found {
		t.Fatal("login survived delete")
	}
}

//nolint:paralleltest // the keyring mock is process-wide
func TestLoadWhileSaving(t *testing.T) {
	for name, mock := range map[string]func(){
		"keychain": keyring.MockInit,
		"file":     func() { keyring.MockInitWithError(keyring.ErrUnsupportedPlatform) },
	} {
		mock()

		store := &keep.Store{Hub: "https://hub.example", Dir: t.TempDir()}
		entry := keep.Entry{Pass: "p", Login: "acme"}
		save := func() {
			err := store.Save(entry)
			if err != nil {
				t.Error(name, err)
			}
		}

		save()

		var saving sync.WaitGroup

		saving.Go(func() {
			for range 200 {
				save()
			}
		})

		for range 200 {
			got, found := store.Load()
			if !found || got != entry {
				t.Error(name, "lost the login while saving it")

				break
			}
		}

		saving.Wait()
	}
}

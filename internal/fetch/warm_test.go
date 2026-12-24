package fetch_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

func warmTars(t *testing.T) map[string][]byte {
	t.Helper()

	tars := map[string][]byte{}
	for _, name := range []string{"lib", "one", "two", "three"} {
		tars[name] = fetchtest.TarWith(t, "module "+name+"\n")
	}

	return tars
}

func warmHub(t *testing.T, tars map[string][]byte) *fetchtest.Hub {
	t.Helper()

	served := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: tars["lib"]})

	for _, name := range []string{"one", "two", "three"} {
		served.AddPackage(t, "acme", name, map[string][]byte{v100: tars[name]})
	}

	for name, tar := range tars {
		served.Packed[sumOf(tar)] = zst(t, []byte("not "+name))
	}

	return served
}

func sumOf(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

func warmed(t *testing.T, served *fetchtest.Hub, tars map[string][]byte) *fetch.Client {
	t.Helper()

	client := served.Client()
	client.Reuse, client.CacheDir = true, t.TempDir()

	pkgs := make([]lock.Package, 0, len(tars))

	for name := range tars {
		var pkg lock.Package

		pkg.Name, pkg.Version = "github.com/acme/"+name, v100
		pkgs = append(pkgs, pkg)
	}

	client.WarmArchives(context.Background(), t.TempDir(), fetch.LockSpecs(pkgs))

	return client
}

func TestReadAheadTurnsToThePlainTarWhenAPackedCopyIsBad(t *testing.T) {
	t.Parallel()

	tars := warmTars(t)
	served := warmHub(t, tars)
	client := warmed(t, served, tars)
	client.Offline = true

	for name, tar := range tars {
		got, err := fetch.Download(context.Background(), client, sumOf(tar))
		if err != nil || !bytes.Equal(got, tar) {
			t.Errorf("%s: %d bytes, %v", name, len(got), err)
		}
	}
}

func TestReadAheadLeavesABadTarToTheCheck(t *testing.T) {
	t.Parallel()

	tars := warmTars(t)
	served := warmHub(t, tars)
	served.Mutate = func(path string, body []byte) []byte {
		if path == "/a/"+sumOf(tars["two"]) {
			return []byte("wrong")
		}

		return body
	}

	client := warmed(t, served, tars)

	for name := range tars {
		_, err := client.Fetch(context.Background(), t.TempDir(), "github.com/acme/"+name+"@"+v100)
		if errors.Is(err, fetch.ErrVerify) != (name == "two") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestReadAheadStopsAtTheStatedSize(t *testing.T) {
	t.Parallel()

	got, err := fetch.ReadAhead(strings.NewReader(strings.Repeat("x", 1<<20)), 100)
	if err != nil || len(got) > 101 {
		t.Fatalf("%d bytes, %v", len(got), err)
	}
}

package fetch_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	libName  = "lib"
	leafName = "leaf"
)

const acmeLeaf = "acme/leaf"

func pkgTar(t *testing.T, deps ...string) []byte {
	t.Helper()

	return fetchtest.TarManifest(
		t,
		"module m\n",
		fmt.Sprintf(`{"deps":[%s]}`, strings.Join(deps, ",")),
	)
}

func dep(name, version string) string {
	return fmt.Sprintf(`{"name":%q,"version":%q}`, name, version)
}

func graphHub(t *testing.T, app []byte, others map[string][]byte) *fetchtest.Hub {
	t.Helper()

	hub := fetchtest.New(t, "acme", "app", map[string][]byte{v100: app})

	for name, data := range others {
		hub.AddPackage(t, "acme", name, map[string][]byte{v100: data})
	}

	return hub
}

func TestAddTreeInstallsTwoLevels(t *testing.T) {
	t.Parallel()

	hub := graphHub(t, pkgTar(t, dep(acmeLib, v100)), map[string][]byte{
		libName:  pkgTar(t, dep(acmeLeaf, v100)),
		leafName: pkgTar(t),
	})
	dir := t.TempDir()

	got, err := hub.Client().AddTree(context.Background(), dir, "acme/app", true)
	if err != nil || len(got) != 3 {
		t.Fatalf("%v %v", got, err)
	}

	file, err := lock.Read(dir)
	if err != nil || len(file.Packages) != 3 {
		t.Fatalf("%+v %v", file, err)
	}

	for name, direct := range map[string]bool{"acme/app": true, acmeLib: false, acmeLeaf: false} {
		row, found := file.Find(name)
		if !found || row.Direct != direct {
			t.Fatalf("%s: %+v", name, row)
		}
	}

	if fetch.MissingDeps(dir, file, &file.Packages[0]) {
		t.Fatal("deps are all locked")
	}
}

func TestAddTreeSharedDependencyOnce(t *testing.T) {
	t.Parallel()

	hub := graphHub(t, pkgTar(t, dep(acmeLib, v100), dep(acmeLeaf, v100)), map[string][]byte{
		libName:  pkgTar(t, dep(acmeLeaf, v100)),
		leafName: pkgTar(t),
	})
	dir := t.TempDir()

	got, err := hub.Client().AddTree(context.Background(), dir, "acme/app", true)
	if err != nil || len(got) != 3 {
		t.Fatalf("%v %v", got, err)
	}
}

func TestAddTreeRefusesVersionConflict(t *testing.T) {
	t.Parallel()

	hub := graphHub(t, pkgTar(t, dep(acmeLib, v100), dep("acme/other", v100)), map[string][]byte{
		libName:  pkgTar(t, dep(acmeLeaf, v100)),
		"other":  pkgTar(t, dep(acmeLeaf, "2.0.0")),
		leafName: pkgTar(t),
	})
	dir := t.TempDir()

	_, err := hub.Client().AddTree(context.Background(), dir, "acme/app", true)
	if !errors.Is(err, fetch.ErrRefused) {
		t.Fatalf("want a refusal, got %v", err)
	}

	for _, want := range []string{
		"acme/app@1.0.0 -> acme/lib@1.0.0 -> acme/leaf@1.0.0",
		"acme/app@1.0.0 -> acme/other@1.0.0 -> acme/leaf@2.0.0",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("%q missing from %v", want, err)
		}
	}

	file, readErr := lock.Read(dir)
	if readErr != nil || len(file.Packages) != 0 {
		t.Fatalf("lock must stay empty: %+v %v", file, readErr)
	}
}

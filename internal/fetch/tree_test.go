package fetch_test

import (
	"context"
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

const acmeLeaf = "github.com/acme/leaf"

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

	got, err := hub.Client().AddTree(context.Background(), dir, "github.com/acme/app", true)
	if err != nil || len(got) != 3 {
		t.Fatalf("%v %v", got, err)
	}

	file, err := lock.Read(dir)
	if err != nil || len(file.Packages) != 3 {
		t.Fatalf("%+v %v", file, err)
	}

	for name, direct := range map[string]bool{"github.com/acme/app": true, acmeLib: false, acmeLeaf: false} {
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

	got, err := hub.Client().AddTree(context.Background(), dir, "github.com/acme/app", true)
	if err != nil || len(got) != 3 {
		t.Fatalf("%v %v", got, err)
	}
}

func TestAddTreeTakesTheHighestVersionAskedFor(t *testing.T) {
	t.Parallel()

	const v200 = "2.0.0"

	hub := graphHub(t, pkgTar(t, dep(acmeLib, v100), dep("acme/other", v100)), map[string][]byte{
		libName: pkgTar(t, dep(acmeLeaf, v100)),
		"other": pkgTar(t, dep(acmeLeaf, v200)),
		"extra": pkgTar(t),
	})
	hub.AddPackage(t, "acme", leafName, map[string][]byte{
		v100: pkgTar(t, dep("acme/extra", v100)), v200: pkgTar(t), "3.0.0": pkgTar(t),
	})

	dir := t.TempDir()
	client := hub.Client()

	var said strings.Builder

	client.Notes = &said

	got, err := client.AddTree(context.Background(), dir, "github.com/acme/app", true)
	if err != nil || len(got) != 4 {
		t.Fatal(got, err)
	}

	want := "Warning: github.com/acme/leaf is needed in two versions: github.com/acme/lib@1.0.0 asks for 1.0.0 " +
		"and github.com/acme/other@1.0.0 asks for 2.0.0. rtly takes 2.0.0.\n"
	if strings.Count(said.String(), want) != 1 {
		t.Fatal(said.String())
	}

	file, err := lock.Read(dir)
	row, _ := file.Find(acmeLeaf)

	if err != nil || len(file.Packages) != 4 || row.Version != v200 {
		t.Fatal(file, err)
	}
}

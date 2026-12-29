package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

//nolint:gocritic // nonamedreturns forbids the names it asks for
func handLeaf(t *testing.T) (*fetchtest.Hub, string) {
	t.Helper()

	served := fetchtest.NewWith(t, "acme", "leaf", releasesOf(map[string][]byte{
		ver100: fetchtest.TarManifest(t, "module a\n", "{}"),
	}))
	served.AddReleases(t, libName, releasesOf(map[string][]byte{ver100: depTar(t, ver100)}))
	runHub(t, served)
	writeFile(t, moduleFile, appModule)
	mustRun(t, cmdAdd, libName)

	file, err := lock.Read(".")
	if err != nil {
		t.Fatal(err)
	}

	leaf, _ := file.Find(leafName)
	lib, _ := file.Find(libName)
	hand := fmt.Sprintf("bazel_dep(name = %q, repo_name = \"myleaf\", dev_dependency = True)\n",
		leaf.ModuleName())
	text := strings.Replace(read(t, moduleFile),
		fmt.Sprintf("name = %q, version = %q", lib.ModuleName(), ver100),
		fmt.Sprintf("name = %q, version = \"0.9.0\"", lib.ModuleName()), 1)
	writeFile(t, moduleFile, text+hand)

	return served, hand
}

func TestLockLeavesAHandWrittenIndirectLineAlone(t *testing.T) { //nolint:paralleltest // t.Chdir
	_, hand := handLeaf(t)

	mustRun(t, cmdLock)

	if got := read(t, moduleFile); !strings.Contains(got, hand) {
		t.Errorf("want %q in:\n%s", hand, got)
	}
}

func TestUpdateOnlyAddsAVersionToAHandWrittenLine(t *testing.T) { //nolint:paralleltest // t.Chdir
	served, hand := handLeaf(t)
	served.AddReleases(t, libName, releasesOf(map[string][]byte{
		ver100: depTar(t, ver100), ver110: depTar(t, ver100),
	}))

	mustRun(t, cmdUpdate)

	want := strings.Replace(hand, "\", repo_name", "\", version = \"1.0.0\", repo_name", 1)
	if got := read(t, moduleFile); !strings.Contains(got, want) {
		t.Errorf("want %q in:\n%s", want, got)
	}
}

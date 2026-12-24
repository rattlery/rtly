package main

import (
	"os"
	"strings"
	"testing"
)

func TestTheManifestFollowsTheLock(t *testing.T) { //nolint:paralleltest // t.Chdir
	leafHub(t)
	put(t, "rattlery.json", manifestText(t, anyName, anyVersion))

	stated := func() string {
		raw, err := os.ReadFile("rattlery.json")
		if err != nil {
			t.Fatal(err)
		}

		return string(raw)
	}

	for _, version := range []string{ver100, ver110} {
		out := mustRun(t, cmdAdd, "github.com/acme/leaf@"+version)
		if !strings.Contains(out, "rattlery.json now asks for github.com/acme/leaf "+version+
			" or newer, so users of your published package get that, while this project stays on =") ||
			!strings.Contains(stated(), version) {
			t.Fatal(out, stated())
		}
	}

	spaceOut(t)

	out := mustRun(t, cmdPublish, flagDryRun)
	if !strings.Contains(out, "Depends on github.com/acme/leaf "+ver110+" or newer\n") {
		t.Fatal(out)
	}

	out = mustRun(t, cmdRemove, "leaf")
	if !strings.Contains(out, "rattlery.json no longer lists github.com/acme/leaf.") ||
		strings.Contains(stated(), "leaf") {
		t.Fatal(out, stated())
	}
}

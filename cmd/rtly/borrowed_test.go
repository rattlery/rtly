package main

import (
	"slices"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/pack"
)

//nolint:paralleltest // t.Chdir
func TestPublishFromAFolderTakesTheRepositoryLicence(t *testing.T) {
	_, out, deps := bumpProject(t, takenVersion, "")

	git(t, "init", "-q")
	put(t, "one/rattlery.json", read(t, "rattlery.json"))
	put(t, "one/lib.rt", "x")
	put(t, "LICENSE", "Permission is hereby granted, free of charge")

	packed, err := pack.Pack("one")
	if err != nil {
		t.Fatal(err)
	}

	licence := func(file pack.File) bool { return file.Path == "LICENSE" }
	if !packed.Borrowed || !slices.ContainsFunc(packed.Files, licence) {
		t.Fatalf("files = %v, said %s", packed.Files, out)
	}

	got := packed

	asReleased(t.Context(), deps, "one", &got)

	if !got.Borrowed {
		t.Error("an unpublished version keeps the licence")
	}

	plain, err := pack.PackWithoutLicence("one")
	if err != nil {
		t.Fatal(err)
	}

	released := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		takenVersion: {Time: time.Now(), Claims: provedClaims, Data: unzipped(t, plain.Archive)},
	})
	deps.client.Base = released.Server.URL

	asReleased(t.Context(), deps, "one", &got)

	if got.Borrowed {
		t.Error("a version published without the licence stays as it is")
	}
}

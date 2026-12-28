package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/zalando/go-keyring"
)

const listedManifest = "{\"format\":1}\n"

func listedHub(t *testing.T) *fetchtest.Hub {
	t.Helper()
	keyring.MockInit()

	served := fetchtest.New(t, "github.com/acme", base,
		map[string][]byte{"0.9.0": fetchtest.TarManifest(t, "module old\n", listedManifest)})
	pointAt(t, served)
	t.Chdir(t.TempDir())

	bin := t.TempDir()
	fakePrograms(t, bin)
	t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))

	put(t, "app/"+moduleFile, "module(name = \"app\")\nbazel_dep(name = \"zbase\")\n"+
		"local_path_override(module_name = \"zbase\", path = \"../zbase\")\n")
	put(t, "app/BUILD.bazel", "filegroup(name = \"g\", srcs = [\"@zbase//:f\"])\n")
	put(t, "zbase/"+moduleFile, "module(name = \"zbase\")\n")
	statePackage(t, appDir, ver100)

	return served
}

// statePackage gives the folder the rattlery.json of a package at version.
func statePackage(t *testing.T, name, version string) {
	t.Helper()
	put(t, name+"/README.md", "A library.\n")

	err := os.RemoveAll(filepath.Join(name, pack.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}

	mustRun(t, cmdInit, "--name", "github.com/acme/"+name, "--version", version,
		"--license", "MIT", name)
}

// stated gives what stateSiblings warns of, and the dependencies app/rattlery.json then has.
func stated(t *testing.T, served *fetchtest.Hub, version string) (string, []manifest.Dep) {
	t.Helper()
	statePackage(t, base, version)

	var buf bytes.Buffer

	deps := testEnv(&buf)
	deps.client = &hub.Client{Base: served.Server.URL, HTTP: http.DefaultClient}

	said, err := stateSiblings(t.Context(), deps, "app")
	if err != nil {
		t.Fatal(err)
	}

	man, ok := statedManifest("app")
	if !ok {
		t.Fatal("app/rattlery.json cannot be read")
	}

	return strings.Join(said, "\n"), man.Deps
}

func TestAYankedSiblingIsStatedAndNamed(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := listedHub(t)
	served.Mutate = func(path string, body []byte) []byte {
		if !strings.HasPrefix(path, "/index/") {
			return body
		}

		return bytes.ReplaceAll(body, []byte(`"yanked":false`), []byte(`"yanked":true`))
	}

	said, deps := stated(t, served, "0.9.0")
	if !strings.Contains(said, siblingName+"@0.9.0 is yanked") || len(deps) != 1 {
		t.Fatal(said, deps)
	}
}

func TestASiblingWaitingForItsWitnessIsStatedAsListed(t *testing.T) {
	served := listedHub(t)
	vkey, sign := testCosigner(t)
	t.Setenv("RTLY_WITNESS_KEYS", vkey)

	served.Mutate = sign
	stated(t, served, "0.9.0")

	served.Mutate = nil
	served.AddReleases(t, siblingName, map[string]fetchtest.Release{
		ver100: {
			Data: fetchtest.TarManifest(t, "module new\n", listedManifest),
			Time: time.Time{}, Claims: "",
		},
	})

	said, deps := stated(t, served, ver100)
	want := manifest.Dep{
		Name: siblingName, Version: ver100, Manifest: manifest.Hash([]byte(listedManifest)),
	}

	if !strings.Contains(said, "still waits for its witness") || !slices.Contains(deps, want) {
		t.Fatal(said, deps)
	}
}

func TestInitNamesNoPublishThatMayBeDone(t *testing.T) { //nolint:paralleltest // t.Chdir
	listedHub(t)
	statePackage(t, base, ver100)

	got := strings.Join(depWarnings(t.Context(), pack.NewListing(appDir)), "\n")
	if !strings.Contains(got, "rtly publish states it once "+siblingName+" is on the hub") {
		t.Fatal(got)
	}
}

// testCosigner gives a witness key and what adds its signature to the checkpoint.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func testCosigner(t *testing.T) (string, func(string, []byte) []byte) {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	const name, stamp = "w.test/one", 1700000000

	sum := sha256.Sum256(append([]byte(name+"\n\x04"), pub...))
	witnessID := sum[:4]
	vkey := name + "+" + hex.EncodeToString(witnessID) + "+" +
		base64.StdEncoding.EncodeToString(append([]byte{0x04}, pub...))

	return vkey, func(path string, body []byte) []byte {
		if path != "/log/checkpoint" {
			return body
		}

		text, _, _ := strings.Cut(string(body), "\n\n")
		msg := "cosignature/v1\ntime 1700000000\n" + text + "\n"
		raw := binary.BigEndian.AppendUint64(slices.Clone(witnessID), stamp)
		raw = append(raw, ed25519.Sign(priv, []byte(msg))...)

		return append(body, "— "+name+" "+base64.StdEncoding.EncodeToString(raw)+"\n"...)
	}
}

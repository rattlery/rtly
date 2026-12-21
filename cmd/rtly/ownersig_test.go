package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/canon"
	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/zalando/go-keyring"
)

const (
	missingArchive = "a.tar.gz"
	sigName        = "acme/lib"
)

type offline struct {
	pub               hybrid.PublicKey
	dir, archive, sig string
	keyFile           string
	data, tar         []byte
}

func manifestText(t *testing.T, name, version string) string {
	t.Helper()

	man := manifest.Manifest{
		Name: name, Version: version, Description: "Library", License: "MIT",
		Toolchain: manifest.Hash([]byte("tc")), CacheKey: "", Keywords: nil, Deps: []manifest.Dep{},
		Files: []manifest.File{{Role: "source", Hash: manifest.Hash([]byte("s")), Size: 1}},
	}

	key, code := manifest.CacheKey(man)
	if code != "" {
		t.Fatal(code)
	}

	man.CacheKey = key

	text, err := manifest.Encode(man)
	if err != nil {
		t.Fatal(err)
	}

	return string(text)
}

//nolint:nonamedreturns // names document two results
func makeArchive(t *testing.T, path, name, version string) (data, tar []byte) {
	t.Helper()

	tar = fetchtest.TarManifest(t, "module lib\n", manifestText(t, name, version))

	var packed bytes.Buffer

	zip := gzip.NewWriter(&packed)

	_, err := zip.Write(tar)
	if err != nil {
		t.Fatal(err)
	}

	err = zip.Close()
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, path, packed.String())

	return packed.Bytes(), tar
}

func newOffline(t *testing.T) offline {
	t.Helper()

	dir := t.TempDir()
	keyFile := filepath.Join(dir, "owner.key")

	pub, err := ownerkey.Create(keyFile)
	if err != nil {
		t.Fatal(err)
	}

	got := offline{
		pub:     pub,
		dir:     dir,
		archive: filepath.Join(dir, initman.ArchiveFile),
		sig:     filepath.Join(dir, "owner.sig"),
		keyFile: keyFile,
		data:    nil,
		tar:     nil,
	}
	got.data, got.tar = makeArchive(t, got.archive, sigName, ver100)
	writeFile(t, filepath.Join(dir, initman.ClaimsFile), "{}")

	return got
}

func signTo(t *testing.T, archivePath, keyFile, out string) {
	t.Helper()

	code, _, errText := runCLI(t, cmdSign, archivePath, flagKey, keyFile, flagSigOut, out)
	if code != exitOK {
		t.Fatalf("sign: code %d, err %q", code, errText)
	}
}

func TestSignMakesTheHubsMessageSignature(t *testing.T) {
	t.Parallel()

	off := newOffline(t)

	code, out, errText := runCLI(t, cmdSign, off.archive, flagKey, off.keyFile, flagSigOut, off.sig)
	if code != exitOK {
		t.Fatalf("code %d, err %q", code, errText)
	}

	if !strings.Contains(out, sigName+" "+ver100) {
		t.Errorf("the name and version are not shown: %q", out)
	}

	text, err := os.ReadFile(off.sig)
	if err != nil {
		t.Fatal(err)
	}

	raw, err := canon.DecodeBase64(strings.TrimSpace(string(text)))
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256(off.tar)
	message := []byte("rattlery publish\n" + sigName + "\n" + ver100 + "\n" +
		hex.EncodeToString(sum[:]) + "\n")

	err = hybrid.Verify(off.pub, hybrid.ContextStatement, message, raw)
	if err != nil {
		t.Fatalf("the hub's message does not verify: %v", err)
	}

	other := []byte(
		"rattlery publish\n" + sigName + "\n1.0.1\n" + hex.EncodeToString(sum[:]) + "\n",
	)
	if hybrid.Verify(off.pub, hybrid.ContextStatement, other, raw) == nil {
		t.Error("the signature also verifies for another version")
	}
}

func TestSignTakesNameAndVersionFromTheManifest(t *testing.T) {
	t.Parallel()

	off := newOffline(t)
	next := filepath.Join(off.dir, "next.tar.gz")
	_, tar := makeArchive(t, next, "acme/other", "2.3.4")
	signTo(t, next, off.keyFile, off.sig)

	text, err := os.ReadFile(off.sig)
	if err != nil {
		t.Fatal(err)
	}

	raw, err := canon.DecodeBase64(strings.TrimSpace(string(text)))
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256(tar)
	message := []byte("rattlery publish\nacme/other\n2.3.4\n" + hex.EncodeToString(sum[:]) + "\n")

	err = hybrid.Verify(off.pub, hybrid.ContextStatement, message, raw)
	if err != nil {
		t.Fatalf("the manifest's name and version were not signed: %v", err)
	}
}

func TestSignRefusesToOverwrite(t *testing.T) {
	t.Parallel()

	off := newOffline(t)
	keyBefore := readText(t, off.keyFile)
	archiveBefore := readText(t, off.archive)

	for _, target := range []string{off.keyFile, off.archive} {
		code, _, errText := runCLI(
			t, cmdSign, off.archive, flagKey, off.keyFile, flagSigOut, target,
		)
		if code != exitUsage || !strings.Contains(errText, "already exists") {
			t.Errorf("%s: code %d, err %q", target, code, errText)
		}
	}

	if readText(t, off.keyFile) != keyBefore || readText(t, off.archive) != archiveBefore {
		t.Error("a file was overwritten")
	}
}

func TestSignRefusesANonFileKey(t *testing.T) {
	t.Parallel()

	off := newOffline(t)

	code, _, errText := runCLI(t, cmdSign, off.archive, flagKey, off.dir, flagSigOut, off.sig)
	if code == exitOK || !strings.Contains(errText, "not a file") {
		t.Errorf("code %d, err %q", code, errText)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()

	text, err := os.ReadFile(path) //nolint:gosec // a test path
	if err != nil {
		t.Fatal(err)
	}

	return string(text)
}

func TestSignUsage(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{cmdSign, missingArchive},
		{cmdSign, flagSigOut, "x"},
		{cmdSign, missingArchive, flagSigOut},
		{cmdSign, missingArchive, flagSigOut, "x", flagName, sigName},
		{cmdSign, missingArchive, flagSigOut, "x", flagVersion, ver100},
		{cmdSign, missingArchive, flagSigOut, "x", flagKey},
	} {
		code, _, _ := runCLI(t, args...)
		if code != exitUsage {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

func publishTo(
	t *testing.T,
	off *offline,
	extra ...string,
) (code int, errText string) { //nolint:nonamedreturns // names document two results
	t.Helper()

	args := append([]string{cmdPublish, flagArchive, off.archive}, extra...)
	code, _, errText = runCLI(t, args...)

	return code, errText
}

func ownerHub(t *testing.T, off *offline) *fetchtest.Hub {
	t.Helper()

	keyring.MockInit()
	t.Setenv(ownerkey.EnvKey, filepath.Join(t.TempDir(), "none"))

	live := fetchtest.New(t, "acme", "lib", map[string][]byte{"0.0.1": off.tar})
	t.Setenv("RTLY_HUB", live.Server.URL)

	text, err := ownerkey.PublicText(off.pub)
	if err != nil {
		t.Fatal(err)
	}

	live.OwnerKeys, live.KeyRequired = []string{text}, true

	err = keep.Default(live.Server.URL).Save(keep.Entry{Pass: "p1", Login: "acme"})
	if err != nil {
		t.Fatal(err)
	}

	return live
}

func TestPublishArchiveSendsTheExactBytesWithTheSignature(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	live := ownerHub(t, &off)
	signTo(t, off.archive, off.keyFile, off.sig)

	code, _, errText := runCLI(t, cmdPublish, flagArchive, off.archive, "--signature", off.sig)
	if code != exitOK {
		t.Fatalf("publish: code %d, err %q", code, errText)
	}

	if len(live.Uploads) != 1 || !bytes.Equal(live.Uploads[0].Archive, off.data) ||
		live.Uploads[0].Claims != "{}" || live.Uploads[0].Signature == "" ||
		live.Uploads[0].Name != sigName || live.Uploads[0].Version != ver100 {
		t.Fatalf("hub got %+v", live.Uploads)
	}
}

func TestPublishArchiveShowsTheManifestValues(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	_ = ownerHub(t, &off)
	signTo(t, off.archive, off.keyFile, off.sig)

	code, out, errText := runCLI(t, cmdPublish, flagArchive, off.archive, "--signature", off.sig)
	if code != exitOK || !strings.Contains(out, "Publishing "+sigName+" "+ver100) {
		t.Errorf("code %d, out %q, err %q", code, out, errText)
	}
}

func TestPublishArchiveRefusesAWrongOrMissingSignature(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	live := ownerHub(t, &off)

	stranger := filepath.Join(t.TempDir(), "stranger.key")

	_, err := ownerkey.Create(stranger)
	if err != nil {
		t.Fatal(err)
	}

	otherName := filepath.Join(off.dir, "name.tar.gz")
	makeArchive(t, otherName, "acme/other", ver100)

	otherBuild := filepath.Join(off.dir, "build.tar.gz")
	makeArchive(t, otherBuild, sigName, "1.0.1")

	for label, signed := range map[string][2]string{
		"another key":   {stranger, off.archive},
		"another name":  {off.keyFile, otherName},
		"another build": {off.keyFile, otherBuild},
	} {
		sig := filepath.Join(off.dir, strings.ReplaceAll(label, " ", "-")+".sig")
		signTo(t, signed[1], signed[0], sig)

		code, errText := publishTo(t, &off, "--signature", sig)
		if code != exitRefused || !strings.Contains(errText, "matches no key") {
			t.Errorf("%s: code %d, err %q", label, code, errText)
		}
	}

	code, errText := publishTo(t, &off)
	if code != exitRefused || !strings.Contains(errText, "needs a signature") {
		t.Errorf("no signature: code %d, err %q", code, errText)
	}

	if len(live.Uploads) != 0 {
		t.Errorf("the hub accepted %d uploads", len(live.Uploads))
	}
}

func TestPublishArchiveNeverSignsLocally(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	live := ownerHub(t, &off)
	t.Setenv(ownerkey.EnvKey, off.keyFile)

	code, errText := publishTo(t, &off)
	if code != exitRefused || !strings.Contains(errText, "needs a signature") {
		t.Errorf("code %d, err %q", code, errText)
	}

	if len(live.Uploads) != 0 {
		t.Errorf("the hub accepted %d uploads", len(live.Uploads))
	}
}

func TestPublishArchiveRefusesAnEmptyOrMissingSignatureFile(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	live := ownerHub(t, &off)
	t.Setenv(ownerkey.EnvKey, off.keyFile)

	writeFile(t, off.sig, " \n")

	for _, path := range []string{off.sig, filepath.Join(off.dir, "none.sig")} {
		code, errText := publishTo(t, &off, "--signature", path)
		if code != exitUsage {
			t.Errorf("%s: code %d, err %q", path, code, errText)
		}
	}

	if len(live.Uploads) != 0 {
		t.Errorf("the hub accepted %d uploads", len(live.Uploads))
	}
}

func TestPublishArchiveUsage(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{cmdPublish, flagArchive, missingArchive, "somedir"},
		{cmdPublish, flagArchive, missingArchive, flagName, sigName},
		{cmdPublish, flagArchive, missingArchive, flagVersion, ver100},
		{cmdPublish, "--signature"},
		{cmdPublish, "--signature", "x"},
		{cmdPublish, "--claims", "x"},
		{cmdPublish, flagName, sigName},
		{cmdPublish, flagVersion, ver100},
	} {
		code, _, _ := runCLI(t, args...)
		if code != exitUsage {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

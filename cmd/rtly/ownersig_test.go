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
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/zalando/go-keyring"
)

const (
	missingArchive = "a.tar.gz"
	sigName        = "acme/lib"
	sigManif       = `{"name":"acme/lib","version":"1.0.0"}`
)

type offline struct {
	pub               hybrid.PublicKey
	dir, archive, sig string
	keyFile           string
	data, tar         []byte
}

func newOffline(t *testing.T) offline {
	t.Helper()

	tar := fetchtest.TarManifest(t, "module lib\n", sigManif)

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
		data:    packed.Bytes(),
		tar:     tar,
	}
	writeFile(t, got.archive, string(got.data))
	writeFile(t, filepath.Join(dir, initman.ClaimsFile), "{}")

	return got
}

func TestSignMakesTheHubsMessageSignature(t *testing.T) {
	t.Parallel()

	off := newOffline(t)

	code, _, errText := runCLI(t, cmdSign, off.archive, flagName, sigName, flagVersion, ver100,
		"--key", off.keyFile, "-o", off.sig)
	if code != exitOK {
		t.Fatalf("code %d, err %q", code, errText)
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

func TestSignUsage(t *testing.T) {
	t.Parallel()

	code, _, _ := runCLI(
		t,
		cmdSign,
		missingArchive,
		flagName,
		"nobar",
		flagVersion,
		ver100,
		"-o",
		"x",
	)
	if code != exitUsage {
		t.Errorf("name without owner: exit %d", code)
	}

	code, _, _ = runCLI(t, cmdSign, missingArchive, flagName, sigName, flagVersion)
	if code != exitUsage {
		t.Errorf("flag without value: exit %d", code)
	}
}

func publishTo(
	t *testing.T,
	off *offline,
	extra ...string,
) (code int, errText string) { //nolint:nonamedreturns // names document two results
	t.Helper()

	args := append([]string{
		cmdPublish, flagArchive, off.archive, flagName, sigName,
		flagVersion, ver100,
	}, extra...)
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

	code, _, errText := runCLI(t, cmdSign, off.archive, flagName, sigName, flagVersion, ver100,
		"--key", off.keyFile, "-o", off.sig)
	if code != exitOK {
		t.Fatalf("sign: code %d, err %q", code, errText)
	}

	code, errText = publishTo(t, &off, "--signature", off.sig)
	if code != exitOK {
		t.Fatalf("publish: code %d, err %q", code, errText)
	}

	if len(live.Uploads) != 1 || !bytes.Equal(live.Uploads[0].Archive, off.data) ||
		live.Uploads[0].Claims != "{}" || live.Uploads[0].Signature == "" {
		t.Fatalf("hub got %+v", live.Uploads)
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

	for label, signed := range map[string][3]string{
		"another key":   {stranger, sigName, ver100},
		"another name":  {off.keyFile, "acme/other", ver100},
		"another build": {off.keyFile, sigName, "1.0.1"},
	} {
		code, _, errText := runCLI(
			t,
			cmdSign,
			off.archive,
			flagName,
			signed[1],
			flagVersion,
			signed[2],
			"--key",
			signed[0],
			"-o",
			off.sig,
		)
		if code != exitOK {
			t.Fatalf("%s: sign: code %d, err %q", label, code, errText)
		}

		code, errText = publishTo(t, &off, "--signature", off.sig)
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

func TestPublishArchiveUsage(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{cmdPublish, flagArchive, missingArchive},
		{cmdPublish, flagArchive, missingArchive, flagName, sigName},
		{cmdPublish, flagArchive, missingArchive, flagName, sigName, flagVersion, ver100, "somedir"},
		{cmdPublish, "--signature"},
	} {
		code, _, _ := runCLI(t, args...)
		if code != exitUsage {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

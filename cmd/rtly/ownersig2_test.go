package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/initman"
)

func TestAnEmptyPublicKeyFileIsAUsageError(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	live := ownerHub(t, &off)
	signTo(t, off.archive, off.keyFile, off.sig)

	empty := filepath.Join(off.dir, "empty.pub")
	writeFile(t, empty, " \n\t\n")

	code, errText := publishTo(t, &off, flagSignature, off.sig, flagPublicKey, empty)
	if code != exitUsage || !strings.Contains(errText, "is empty") || len(live.Uploads) != 0 {
		t.Errorf("code %d, err %q, uploads %d", code, errText, len(live.Uploads))
	}
}

func TestSayWhenTheSignatureWasNotCheckedLocally(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	_ = ownerHub(t, &off)
	signTo(t, off.archive, off.keyFile, off.sig)

	code, out, errText := runCLI(t, cmdPublish, flagArchive, off.archive, flagSignature, off.sig)
	if code != exitOK || !strings.Contains(out, "not checked locally: the hub will check it") {
		t.Errorf("unchecked: code %d, out %q, err %q", code, out, errText)
	}

	code, out, errText = runCLI(
		t, cmdPublish, flagArchive, off.archive, flagSignature, off.sig,
		flagPublicKey, pubFile(t, &off), flagYes,
	)
	if strings.Contains(out, "not checked locally") {
		t.Errorf("checked: code %d, out %q, err %q", code, out, errText)
	}
}

func TestAnOwnerSignatureRefusalDoesNotPointAtLaptopLogin(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	_ = ownerHub(t, &off)
	signTo(t, off.archive, off.keyFile, off.sig)

	swapped := filepath.Join(off.dir, "swapped.json")
	writeFile(t, swapped, `{"swapped":true}`)

	code, errText := publishTo(t, &off, flagSignature, off.sig, flagClaims, swapped)

	named := strings.Contains(errText, "did not match a key registered by the owner")
	if code != exitRefused || !named || strings.Contains(errText, "laptop login") {
		t.Errorf("code %d, err %q", code, errText)
	}
}

func TestSignTakesClaimsAsPackWritesThem(t *testing.T) {
	t.Parallel()

	off := newOffline(t)
	packed := `{"rattlec":"rattle 1","compiler_hash":"sha256:x","properties":[],"axioms":0}`
	writeFile(t, filepath.Join(off.dir, initman.ClaimsFile), packed)
	signTo(t, off.archive, off.keyFile, off.sig)

	if !signedBy(t, &off, off.sig, off.tar, sigName, ver100, packed) {
		t.Error("the signature does not cover the claims as written")
	}
}

func TestSignRefusesEmptyOrInvalidClaims(t *testing.T) {
	t.Parallel()

	off := newOffline(t)

	for name, body := range map[string]string{
		"empty": "", "invalid": "{not json", "null": nullJSON, "list": "[]", "two": "{}{}",
	} {
		path := filepath.Join(off.dir, name+".json")
		writeFile(t, path, body)

		out := filepath.Join(off.dir, name+".sig")

		code, _, errText := runCLI(
			t, cmdSign, off.archive, flagClaims, path, flagKey, off.keyFile, flagSigOut, out,
		)
		if code != exitUsage || !strings.Contains(errText, "not a valid claims file") {
			t.Errorf("%s: code %d, err %q", name, code, errText)
		}

		_, err := os.Stat(out)
		if err == nil {
			t.Errorf("%s: a signature was written", name)
		}
	}
}

func TestSignTakesFiveMegabytesOfClaims(t *testing.T) {
	t.Parallel()

	off := newOffline(t)
	big := filepath.Join(off.dir, "five.json")
	writeFile(t, big, `{"rattlec":"`+strings.Repeat("x", 5<<20)+`"}`)

	code, _, errText := runCLI(
		t, cmdSign, off.archive, flagClaims, big, flagKey, off.keyFile,
		flagSigOut, filepath.Join(off.dir, "five.sig"),
	)
	if code != 0 {
		t.Errorf("code %d, err %q", code, errText)
	}
}

func TestFilesOverTheirCapAreRefused(t *testing.T) {
	t.Parallel()

	off := newOffline(t)

	big := filepath.Join(off.dir, "big.json")
	writeFile(t, big, strings.Repeat(" ", maxClaimsFile+1))

	code, _, errText := runCLI(
		t, cmdSign, off.archive, flagClaims, big, flagKey, off.keyFile,
		flagSigOut, filepath.Join(off.dir, "a.sig"),
	)
	if code != exitUsage || !strings.Contains(errText, "too big") {
		t.Errorf("claims: code %d, err %q", code, errText)
	}

	huge := filepath.Join(off.dir, "huge.tar.gz")

	err := os.WriteFile(huge, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = os.Truncate(huge, fetch.MaxArchive+1)
	if err != nil {
		t.Fatal(err)
	}

	code, _, errText = runCLI(
		t, cmdSign, huge, flagKey, off.keyFile, flagSigOut, filepath.Join(off.dir, "b.sig"),
	)
	if code != exitUsage || !strings.Contains(errText, "too big") {
		t.Errorf("archive: code %d, err %q", code, errText)
	}

	bigKey := filepath.Join(off.dir, "big.key")
	writeFile(t, bigKey, strings.Repeat("a", maxSmallFile+1))

	code, _, errText = runCLI(
		t, cmdSign, off.archive, flagKey, bigKey, flagSigOut, filepath.Join(off.dir, "c.sig"),
	)
	if code == exitOK || !strings.Contains(errText, "too big") {
		t.Errorf("key: code %d, err %q", code, errText)
	}
}

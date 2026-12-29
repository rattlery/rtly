package fetch_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

const checkpointPath = "/log/checkpoint"

type testWitness struct {
	name string
	priv ed25519.PrivateKey
	pub  ed25519.PublicKey
}

func newWitness(t *testing.T, name string) testWitness {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	return testWitness{name: name, priv: priv, pub: pub}
}

func (w testWitness) id() []byte {
	data := append([]byte(w.name+"\n"), 0x04)
	sum := sha256.Sum256(append(data, w.pub...))

	return sum[:4]
}

func (w testWitness) vkey() string {
	return w.name + "+" + hex.EncodeToString(w.id()) + "+" +
		base64.StdEncoding.EncodeToString(append([]byte{0x04}, w.pub...))
}

func (w testWitness) line(text string) string {
	const stamp = 1700000000

	msg := "cosignature/v1\ntime 1700000000\n" + text
	raw := binary.BigEndian.AppendUint64(w.id(), stamp)
	raw = append(raw, ed25519.Sign(w.priv, []byte(msg))...)

	return "— " + w.name + " " + base64.StdEncoding.EncodeToString(raw) + "\n"
}

func cosign(witnesses ...testWitness) func(string, []byte) []byte {
	return func(path string, body []byte) []byte {
		if path != checkpointPath {
			return body
		}

		text, _, _ := strings.Cut(string(body), "\n\n")
		parts := make([]string, 0, 1+len(witnesses))
		parts = append(parts, string(body))

		for _, w := range witnesses {
			parts = append(parts, w.line(text+"\n"))
		}

		return []byte(strings.Join(parts, ""))
	}
}

func addWith(t *testing.T, dir string, mutate func(string, []byte) []byte) error {
	t.Helper()

	hub := newHub(t)
	hub.Mutate = mutate

	_, err := hub.Client().Add(context.Background(), dir, acmeLib)
	if err != nil {
		return fmt.Errorf("add: %w", err)
	}

	return nil
}

func TestNoPolicyIgnoresCosignatures(t *testing.T) {
	t.Setenv("RTLY_WITNESS_KEYS", "")

	err := addWith(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
}

func TestPolicyAcceptsCosignedCheckpoint(t *testing.T) {
	first, second := newWitness(t, "w.test/one"), newWitness(t, "w.test/two")
	t.Setenv("RTLY_WITNESS_KEYS", first.vkey()+","+second.vkey())

	err := addWith(t, t.TempDir(), cosign(first, second))
	if err != nil {
		t.Fatal(err)
	}
}

func TestPolicyRefusesMissingCosignature(t *testing.T) {
	first, second := newWitness(t, "w.test/one"), newWitness(t, "w.test/two")
	t.Setenv("RTLY_WITNESS_KEYS", first.vkey()+" "+second.vkey())

	err := addWith(t, t.TempDir(), cosign(first))
	if err == nil || fetch.ExitCode(err) != fetch.ExitVerify ||
		!strings.Contains(err.Error(), "1 of the 2 required") {
		t.Fatalf("want a verify refusal, got %v", err)
	}
}

func TestPolicyQuorumNeedsOnlyThatMany(t *testing.T) {
	first, second := newWitness(t, "w.test/one"), newWitness(t, "w.test/two")
	t.Setenv("RTLY_WITNESS_KEYS", first.vkey()+" "+second.vkey())
	t.Setenv("RTLY_WITNESS_QUORUM", "1")

	err := addWith(t, t.TempDir(), cosign(second))
	if err != nil {
		t.Fatal(err)
	}
}

func TestPolicyRefusesForgedCosignature(t *testing.T) {
	genuine, forger := newWitness(t, "w.test/one"), newWitness(t, "w.test/one")
	t.Setenv("RTLY_WITNESS_KEYS", genuine.vkey())

	err := addWith(t, t.TempDir(), cosign(forger))
	if err == nil || fetch.ExitCode(err) != fetch.ExitVerify {
		t.Fatalf("want a verify refusal, got %v", err)
	}
}

func TestPolicyFromConfigFile(t *testing.T) {
	t.Setenv("RTLY_WITNESS_KEYS", "")

	wit := newWitness(t, "w.test/one")
	dir := t.TempDir()

	err := os.WriteFile(
		filepath.Join(dir, "rtly.toml"), []byte("witness_keys = [\""+wit.vkey()+"\"]\n"), 0o600,
	)
	if err != nil {
		t.Fatal(err)
	}

	err = addWith(t, dir, nil)
	if err == nil || fetch.ExitCode(err) != fetch.ExitVerify {
		t.Fatalf("want a verify refusal, got %v", err)
	}

	err = addWith(t, t.TempDir(), nil)
	if err != nil {
		t.Fatalf("other folder has no policy: %v", err)
	}
}

func TestBadWitnessKeyIsRefused(t *testing.T) {
	t.Setenv("RTLY_WITNESS_KEYS", "not-a-key")

	err := addWith(t, t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "witness key is not valid") {
		t.Fatalf("got %v", err)
	}
}

func TestQuorumAboveKeysIsRefused(t *testing.T) {
	wit := newWitness(t, "w.test/one")
	t.Setenv("RTLY_WITNESS_KEYS", wit.vkey())
	t.Setenv("RTLY_WITNESS_QUORUM", "2")

	err := addWith(t, t.TempDir(), cosign(wit))
	if err == nil || !strings.Contains(err.Error(), "your own RTLY_WITNESS_QUORUM is 2") {
		t.Fatalf("got %v", err)
	}
}

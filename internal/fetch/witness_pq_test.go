package fetch_test

import (
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

const pqStamp = 1700000000

type pqWitness struct {
	pq *mldsa.PrivateKey
	ed testWitness
}

func newPQWitness(t *testing.T) pqWitness {
	t.Helper()

	priv, err := mldsa.GenerateKey(mldsa.MLDSA44())
	if err != nil {
		t.Fatal(err)
	}

	return pqWitness{pq: priv, ed: newWitness(t, "w.test/pq")}
}

func (w pqWitness) pqID() []byte {
	data := append([]byte(w.ed.name+"\n"), 0x06)
	sum := sha256.Sum256(append(data, w.pq.PublicKey().Bytes()...))

	return sum[:4]
}

func (w pqWitness) vkey() string {
	return w.ed.vkey() + "|" + w.ed.name + "+" + hex.EncodeToString(w.pqID()) + "+" +
		base64.StdEncoding.EncodeToString(append([]byte{0x06}, w.pq.PublicKey().Bytes()...))
}

func (w pqWitness) lines(t *testing.T, text string) string {
	t.Helper()

	parts := strings.Split(text, "\n")

	size, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil {
		t.Fatal(err)
	}

	root, err := base64.StdEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}

	msg := []byte("subtree/v1\n\x00")
	msg = append(msg, byte(len(w.ed.name))) //nolint:gosec // short test name
	msg = append(msg, w.ed.name...)
	msg = binary.BigEndian.AppendUint64(msg, pqStamp)
	msg = append(msg, byte(len(parts[0]))) //nolint:gosec // short test origin
	msg = append(msg, parts[0]...)
	msg = binary.BigEndian.AppendUint64(msg, 0)
	msg = binary.BigEndian.AppendUint64(msg, size)
	msg = append(msg, root...)

	sig, err := w.pq.Sign(rand.Reader, msg, &mldsa.Options{Context: ""})
	if err != nil {
		t.Fatal(err)
	}

	raw := append(binary.BigEndian.AppendUint64(w.pqID(), pqStamp), sig...)

	return w.ed.line(text+"\n") +
		"— " + w.ed.name + " " + base64.StdEncoding.EncodeToString(raw) + "\n"
}

func cosignPQ(t *testing.T, wit pqWitness) func(string, []byte) []byte {
	t.Helper()

	return func(path string, body []byte) []byte {
		if path != checkpointPath {
			return body
		}

		text, _, _ := strings.Cut(string(body), "\n\n")

		return append(body, wit.lines(t, text)...)
	}
}

func cosignEdOnly(wit pqWitness) func(string, []byte) []byte {
	return func(path string, body []byte) []byte {
		if path != checkpointPath {
			return body
		}

		text, _, _ := strings.Cut(string(body), "\n\n")

		return append(body, wit.ed.line(text+"\n")...)
	}
}

func TestPQPolicyAcceptsBothSignatures(t *testing.T) {
	wit := newPQWitness(t)
	t.Setenv("RTLY_WITNESS_KEYS", wit.vkey())

	err := addWith(t, t.TempDir(), cosignPQ(t, wit))
	if err != nil {
		t.Fatal(err)
	}
}

func TestPQPolicyRefusesEd25519Only(t *testing.T) {
	wit := newPQWitness(t)
	t.Setenv("RTLY_WITNESS_KEYS", wit.vkey())

	err := addWith(t, t.TempDir(), cosignEdOnly(wit))
	if err == nil || fetch.ExitCode(err) != fetch.ExitVerify {
		t.Fatalf("want a verify refusal, got %v", err)
	}
}

func TestPQPolicyRefusesOtherPQKey(t *testing.T) {
	wit, other := newPQWitness(t), newPQWitness(t)
	other.ed = wit.ed
	t.Setenv("RTLY_WITNESS_KEYS", wit.vkey())

	err := addWith(t, t.TempDir(), cosignPQ(t, other))
	if err == nil || fetch.ExitCode(err) != fetch.ExitVerify {
		t.Fatalf("want a verify refusal, got %v", err)
	}
}

func TestPlainKeyStillAcceptsPQWitnessLines(t *testing.T) {
	wit := newPQWitness(t)
	t.Setenv("RTLY_WITNESS_KEYS", wit.ed.vkey())

	err := addWith(t, t.TempDir(), cosignPQ(t, wit))
	if err != nil {
		t.Fatal(err)
	}
}

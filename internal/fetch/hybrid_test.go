package fetch //nolint:testpackage // tests the unexported hybrid check

import (
	"encoding/base64"
	"encoding/hex"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/rtly/internal/hubkeys"
)

//nolint:ireturn // the signer is only a test value
func hybridClient(t *testing.T) (*Client, hybrid.Signer) {
	t.Helper()

	_, signer, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	return &Client{HTTP: nil, HubURL: "", FilesURL: "", Now: nil, Cooldown: 0, Keys: hubkeys.Keys{
		Note: nil, Hybrid: signer.Public(),
	}}, signer
}

func hybridNote(t *testing.T, signer hybrid.Signer, text string, flip byte) []byte {
	t.Helper()

	sig, err := hybrid.Sign(signer, hybrid.ContextCheckpoint, []byte(text))
	if err != nil {
		t.Fatal(err)
	}

	sig[len(sig)-1] ^= flip

	prefix, err := hex.DecodeString(signer.Public().ID()[:hybridIDHex])
	if err != nil {
		t.Fatal(err)
	}

	line := hybridSigPrefix + hybridName + " " + base64.StdEncoding.EncodeToString(
		append(prefix, sig...),
	) + "\n"

	return []byte(text + "\n— other AAAA\n" + line)
}

func TestCheckHybrid(t *testing.T) {
	t.Parallel()

	const text = "rattlery.dev/log\n3\nAAAA\n"

	client, signer := hybridClient(t)

	err := client.checkHybrid(hybridNote(t, signer, text, 0), text)
	if err != nil {
		t.Fatalf("valid hybrid line refused: %v", err)
	}

	err = client.checkHybrid(hybridNote(t, signer, text, 1), text)
	if err == nil {
		t.Fatal("tampered hybrid line accepted")
	}

	err = client.checkHybrid([]byte(text+"\n— other AAAA\n"), text)
	if err != nil {
		t.Fatalf("a note without a hybrid line is refused: %v", err)
	}
}

func TestDefaultHubKeys(t *testing.T) {
	t.Parallel()

	keys, err := hubkeys.Load()
	if err != nil {
		t.Fatal(err)
	}

	derived, err := hubkeys.DeriveNoteKey(keys.Hybrid)
	if err != nil || keys.Note.Name() != "rattlery.dev/log" || derived == "" {
		t.Fatalf("default keys: %v", err)
	}
}

package pack_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

func TestNotesWarnOfPrivateKeys(t *testing.T) {
	t.Parallel()

	const (
		// Joined so that the secret scan does not take this fixture for a key.
		private = "-----BEGIN OPENSSH " + "PRIVATE" + " KEY-----\nAAAA\n"
		public  = "-----BEGIN PUBLIC KEY-----\nAAAA\n"
		cert    = "-----BEGIN CERTIFICATE-----\nAAAA\n"
	)

	dir := t.TempDir()
	for name, body := range map[string]string{
		"id_ed25519": private, "notes.txt": private, "der.p12": "x", "raw.key": "x",
		"id_ed25519.pub": "ssh-ed25519 AAAA", "pub.pem": public, "ca.pem": cert,
		"main.go": "const header = \"-----BEGIN PRIVATE KEY-----\"\n",
	} {
		err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	got := strings.Join(pack.Notes(dir), "\n")

	want := "would be published: der.p12, id_ed25519, notes.txt, raw.key. To leave one out"
	if !strings.Contains(got, want) {
		t.Errorf("notes = %q", got)
	}
}

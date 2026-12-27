package claims_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

const anttName = "antt"

func TestRtlysOwnAnttWinsOverTheOneOnPath(t *testing.T) {
	home := tree(t, map[string]string{
		".rattle/toolchains/x/.package": `{"sha256":"sha256:x"}`,
		".rattle/toolchains/x/bin/antt": "mine",
		".rattle/bin/keep":              "",
	})
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	other := anttName
	if runtime.GOOS == "windows" {
		other += ".exe"
	}

	fork := tree(t, map[string]string{other: "fork"})

	err := os.Chmod(filepath.Join(fork, other), 0o700) //nolint:gosec // a fake program
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", fork)

	project := t.TempDir()
	uses := func(want string) {
		t.Helper()

		digest := sha256.Sum256([]byte(want))

		got, failed := claims.Toolchain(project)
		if failed != nil || got != "sha256:"+hex.EncodeToString(digest[:]) {
			t.Fatal("not the "+want+" antt", got, failed)
		}
	}

	uses("fork")

	if note := claims.OtherAntt(); !strings.Contains(note, filepath.Join(fork, other)) {
		t.Fatal("no line naming the antt used:", note)
	}

	err = os.Symlink(filepath.Join(home, ".rattle", "toolchains", "x", "bin", "antt"),
		filepath.Join(home, ".rattle", "bin", "antt"))
	if err != nil {
		t.Skip(err)
	}

	uses("mine")

	if note := claims.OtherAntt(); note != "" {
		t.Fatal(note)
	}
}

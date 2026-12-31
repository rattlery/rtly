package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type sandbox struct {
	command func(name, input string, args ...string) string
	env     []string
}

func isolated(t *testing.T) sandbox {
	t.Helper()

	folder := t.TempDir()
	key := filepath.ToSlash(filepath.Join(folder, "key"))
	allowed := filepath.ToSlash(filepath.Join(folder, "allowed"))
	env := []string{
		"GIT_CONFIG_GLOBAL=" + filepath.Join(folder, "config"), "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.com",
		"GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.com",
	}

	command := func(name, input string, args ...string) string {
		cmd := exec.CommandContext(t.Context(), name, args...) //nolint:gosec // fixed programs

		cmd.Env, cmd.Stdin = append(os.Environ(), env...), strings.NewReader(input)

		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %q: %v %s", name, args, err, out)
		}

		return strings.TrimSpace(string(out))
	}

	command("ssh-keygen", "", "-q", "-t", "ed25519", "-N", "", "-f", key)

	root, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		closeErr := root.Close()
		if closeErr != nil {
			t.Error(closeErr)
		}
	})

	public, err := root.ReadFile("key.pub")
	if err == nil {
		err = root.WriteFile("allowed", []byte(mail+" "+string(public)), private)
	}

	if err == nil {
		err = root.WriteFile(
			"config",
			[]byte("[gpg]\n\tformat = ssh\n[gpg \"ssh\"]\n\tallowedSignersFile = "+
				allowed+"\n[user]\n\tsigningkey = "+key+"\n"),
			private,
		)
	}

	if err != nil {
		t.Fatal(err)
	}

	return sandbox{command, env}
}

func TestSignRebuildsTheTreeAndSignsWithTheOperatorsKey(t *testing.T) {
	t.Parallel()

	box := isolated(t)
	command, env := box.command, box.env
	folder := t.TempDir()
	upstream := filepath.Join(folder, "upstream")

	command("git", "", "init", "--quiet", upstream)
	command("git", "", "-C", upstream, "commit", "--quiet", "--allow-empty", "-m", "parent")
	head := command("git", "", "-C", upstream, "rev-parse", "HEAD")
	listing := "100644 blob " + command(
		"git",
		"x",
		"-C",
		upstream,
		"hash-object",
		"--stdin",
	) + "\tnew\n"
	tree := command("git", listing, "-C", upstream, "mktree", "--missing")

	made, err := signer{upstream, env}.sign(t.Context(), head, tree, listing, "Update: it")
	if err != nil {
		t.Fatal(err)
	}

	// GitHub is sent these fields only, so they alone have to give back the signed commit.
	person := committer + " <" + mail + "> "
	signature := "gpgsig " + strings.ReplaceAll(made.signature, "\n", "\n ")
	rebuilt := func(stamp string) string {
		return "tree " + tree + "\nparent " + head + "\nauthor " + person + stamp + "\ncommitter " + person +
			stamp + "\n" + signature + "\n\nUpdate: it"
	}

	when, err := time.Parse(time.RFC3339, made.date)
	if err != nil {
		t.Fatal(err)
	}

	stamp := strconv.FormatInt(when.Unix(), 10) + " +0000"

	sha := command(
		"git",
		rebuilt(stamp),
		"-C",
		upstream,
		"hash-object",
		"-t",
		"commit",
		"-w",
		"--stdin",
	)
	if sha != made.sha {
		t.Fatalf("rebuilt %s, signed %s", sha, made.sha)
	}

	command("git", "", "-C", upstream, "verify-commit", sha)
}

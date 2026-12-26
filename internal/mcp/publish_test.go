package mcp_test

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	dryReply = `{"dry_run":true,"name":"github.com/acme/json","version":"1.0.0"}`
	full100  = "github.com/acme/json@1.0.0"
)

type scripted struct {
	dry      string
	ran      []string
	loggedIn bool
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (s *scripted) Run(_ context.Context, _ string, args []string) (string, int) {
	line := strings.Join(args, " ")
	s.ran = append(s.ran, line)

	switch {
	case line == "whoami" && !s.loggedIn:
		return "run rtly login --remember\n", 1
	case strings.Contains(line, "--dry-run"):
		return cmp.Or(s.dry, dryReply), 0
	default:
		return "ok", 0
	}
}

func TestPublishUploadsOnlyWhenConfirmed(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	for _, step := range []struct {
		confirm, say, last string
		loggedIn, failed   bool
	}{
		{"", dryReply, "publish --dry-run --json", true, false},
		{"github.com/acme/json@9.9.9", full100, "publish --dry-run --json", true, true},
		{full100, "rtly login --remember", "whoami", false, true},
		{full100, "ok", "publish --yes --confirm " + full100 + " --json", true, false},
	} {
		backend := &scripted{ran: nil, loggedIn: step.loggedIn, dry: ""}
		session := start(t, newServer("http://127.0.0.1:1", backend))

		out, failed := call(t, session, publishName, map[string]any{confirmKey: step.confirm})

		last := backend.ran[len(backend.ran)-1]
		if failed != step.failed || !strings.Contains(out, step.say) || last != step.last {
			t.Errorf("confirm %q: %v %q %v", step.confirm, failed, out, backend.ran)
		}
	}
}

func TestUploadNamesFilesChangedSinceTheDryRun(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")

	dir := t.TempDir()
	write := func(name, body string) {
		err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}
	listing := func(names ...string) string {
		return `{"name":"github.com/acme/json","version":"1.0.0","files":[{"path":"` +
			strings.Join(names, `"},{"path":"`) + `"}]}`
	}

	write("kept", "1")
	write("edited", "1")
	write("gone", "1")

	backend := &scripted{ran: nil, loggedIn: true, dry: listing("kept", "edited", "gone")}
	session := start(t, newServer("http://127.0.0.1:1", backend))
	call(t, session, publishName, map[string]any{dirKey: dir})

	write("edited", "2")
	write("new", "1")

	backend.dry = listing("kept", "edited", "new")

	out, failed := call(t, session, publishName, map[string]any{dirKey: dir, confirmKey: full100})

	want := "changed since the last dry run: changed edited, removed gone, added new."
	if failed || !strings.Contains(out, want) {
		t.Error(failed, out)
	}
}

func TestInitAndClaimsRunTheCommands(t *testing.T) {
	t.Parallel()

	backend := &scripted{ran: nil, loggedIn: false, dry: ""}
	session := start(t, newServer("http://127.0.0.1:1", backend))

	args := map[string]any{nameKey: full100, "license": "MIT", "update_ci": true, "ci": true}

	call(t, session, "init", args)
	call(t, session, "claims", map[string]any{})

	want := "init --name " + full100 + " --license MIT --update-ci;claims --json"
	if got := strings.Join(backend.ran, ";"); got != want {
		t.Errorf("ran %q, want %q", got, want)
	}
}

func TestPublishAllUploadsOnlyWhatTheDryRunListed(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")

	const list = "github.com/acme/a@1.0.0,github.com/acme/b@2.0.0"

	for _, step := range []struct {
		confirm, last string
	}{
		{"", "publish --all --dry-run --json"},
		{full100, "publish --all --dry-run --json"},
		{list, "publish --all --yes --confirm " + list + " --json"},
	} {
		backend := &scripted{ran: nil, loggedIn: true, dry: `{"packages":[` +
			`{"name":"github.com/acme/b","version":"2.0.0","status":"to publish"},` +
			`{"name":"github.com/acme/a","version":"1.0.0","status":"to publish"},` +
			`{"name":"github.com/acme/c","version":"1.0.0","status":"already published"}]}`}
		session := start(t, newServer("http://127.0.0.1:1", backend))

		call(t, session, publishName, map[string]any{"all": true, confirmKey: step.confirm})

		if last := backend.ran[len(backend.ran)-1]; last != step.last {
			t.Errorf("confirm %q: ran %q", step.confirm, backend.ran)
		}
	}
}

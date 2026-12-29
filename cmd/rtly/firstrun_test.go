package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/pack"
)

func textEnv(out *bytes.Buffer, client *hub.Client) env {
	return env{
		stdin:      strings.NewReader(""),
		stdout:     out,
		errlog:     log.New(&bytes.Buffer{}, "", 0),
		progress:   nil,
		client:     client,
		canPublish: true,
	}
}

func TestQueuedNamesThePackagePageFromTheHub(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		reply(t, resp, `{"site":"https://example.test"}`)
	}))
	t.Cleanup(srv.Close)

	var out bytes.Buffer

	sayQueued(
		context.Background(),
		textEnv(&out, &hub.Client{Base: srv.URL, HTTP: srv.Client()}),
		pkgAB,
	)

	want := "https://example.test/packages/github.com/a/b\nQueued for the re-check: its state is on that page.\n"
	if out.String() != want {
		t.Errorf("%q", out.String())
	}
}

func TestClaimsPrintsASummaryUnlessJSONIsAsked(t *testing.T) {
	t.Parallel()

	got := claims.Report{
		Claims: []byte(
			`{"properties":[{"name":"a","status":"proved"},{"name":"b","status":"open"}]}`,
		),
		Libraries: []string{"lib: 1 of 2 proved"},
		Warnings:  nil, TestsFailed: nil,
	}

	var plain, asJSON bytes.Buffer

	printClaimsSummary(textEnv(&plain, nil), &got)

	want := "lib: 1 of 2 proved\nClaims: 2, proved: 1. rtly claims --json prints each one.\n"
	if plain.String() != want {
		t.Errorf("%q", plain.String())
	}

	printClaimsJSON(textEnv(&asJSON, nil), &got)

	if asJSON.String() != string(got.Claims)+"\n" {
		t.Errorf("%q", asJSON.String())
	}
}

func dropBlob(t *testing.T, dir, path string) {
	t.Helper()

	blob, err := pack.Git(
		t.Context(),
		dir,
		"rev-parse",
		path,
	)
	if err != nil {
		t.Fatal(err)
	}

	id := strings.TrimSpace(string(blob))
	object := filepath.Join(dir, ".git", "objects", id[:2], id[2:])

	err = errors.Join(os.Chmod(object, 0o600), os.Remove(object))
	if err != nil {
		t.Fatal(err)
	}
}

func TestNextStepSaysWhenTheTagLacksTheWorkflow(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	git := func(args ...string) {
		settings := []string{
			"-c", "user.name=t", "-c", "user.email=t@example.test",
			"-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false",
		}

		_, err := pack.Git(t.Context(), dir, append(settings, args...)...)
		if err != nil {
			t.Fatal(args, err)
		}
	}
	next := func() string {
		var out bytes.Buffer

		sayNext(context.Background(), textEnv(&out, nil), project{
			dir: dir, name: "", version: ver100, written: true,
		})

		return out.String()
	}

	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "one")

	if got := next(); !strings.Contains(got, "push the tag v"+ver100) {
		t.Errorf("untagged: %q", got)
	}

	git("tag", "v"+ver100)

	if got := next(); !strings.Contains(got, "already exists without the workflow") {
		t.Errorf("tag without workflow: %q", got)
	} else if strings.Contains(got, "push -f") || !strings.Contains(got, "first release") {
		t.Errorf("must not suggest moving a tag: %q", got)
	}

	put(t, filepath.Join(dir, ".github", "workflows", "rattlery.yml"), writtenCI)
	git("add", ".")
	git("commit", "-q", "-m", "two")
	git("tag", "-f", "v"+ver100)

	git("commit", "-q", "--allow-empty", "-m", "three")

	if got := next(); !strings.Contains(got, "already exists: run rtly bump patch") ||
		strings.Contains(got, "git push") {
		t.Errorf("tag on another commit: %q", got)
	}

	dropBlob(t, dir, "v"+ver100+":.github/workflows/rattlery.yml")

	if got := next(); strings.Contains(got, "without the workflow") {
		t.Errorf("workflow file not in a partial clone: %q", got)
	}
}

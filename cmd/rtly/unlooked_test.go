package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// breakPaths makes the hub answer status for the paths holding any of parts.
func breakPaths(handler http.Handler, status int, parts ...string) http.Handler {
	return http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		for _, part := range parts {
			if strings.Contains(req.URL.Path, part) {
				resp.WriteHeader(status)

				return
			}
		}

		handler.ServeHTTP(resp, req)
	})
}

func TestAPublishThatWorkedIsNotCalledTamperedForAnUnreadProof(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	live := ownerHub(t, &off)
	live.KeyRequired = false
	live.Server.Config.Handler = breakPaths(
		live.Server.Config.Handler, http.StatusServiceUnavailable, "/v0/log/proof/", "/log/tile/",
	)

	t.Chdir(off.dir)

	code, out, errText := runCLI(t, cmdPublish, flagArchive, off.archive)
	if code != exitOK || !strings.Contains(out, "Not checked yet") {
		t.Fatal(code, out, errText)
	}
}

func TestAnArchiveWithTheShortNameChecksOutAfterPublishing(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	live := ownerHub(t, &off)
	live.KeyRequired = false
	off.data, off.tar = makeArchive(t, off.archive, "acme/lib", ver100)

	t.Chdir(off.dir)

	code, out, errText := runCLI(t, cmdPublish, flagArchive, off.archive)
	if code != exitOK || !strings.Contains(out, "holds exactly this upload") ||
		!strings.Contains(out, "rtly yank github.com/acme/lib@") {
		t.Fatal(code, out, errText)
	}
}

func TestVerifyAndInfoSayWhatTheyCouldNotLookUp(t *testing.T) {
	off := newOffline(t)
	live := ownerHub(t, &off)
	live.Advisories = `{"advisories":[]}`

	t.Chdir(t.TempDir())
	mustRun(t, "add", "github.com/acme/lib@0.0.1")

	// The files copy keeps serving what it has.
	files := httptest.NewServer(live.Server.Config.Handler)
	t.Cleanup(files.Close)
	t.Setenv("RTLY_FILES", files.URL)

	live.Server.Config.Handler = breakPaths(
		live.Server.Config.Handler, http.StatusInternalServerError, "/v0/packages/",
	)

	code, out, errText := runCLI(t, cmdVerify)
	if code != exitNetwork || !strings.Contains(out+errText, "could not check") {
		t.Error(code, out, errText)
	}

	code, out, errText = runCLI(t, "audit")
	if code != exitNetwork || strings.Contains(out, "No problems found") {
		t.Error(code, out, errText)
	}

	code, out, errText = runCLI(t, "info", "github.com/acme/lib")
	if code != exitNetwork || !strings.Contains(out, wordNotAsked) ||
		strings.Contains(out, wordUnchecked) {
		t.Error(code, out, errText)
	}

	mustRun(t, "fetch")
}

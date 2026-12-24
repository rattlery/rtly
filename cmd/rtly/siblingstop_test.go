package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/pack"
)

// publishListed publishes app, whose sibling the hub lists, and wants nothing uploaded.
func publishListed(t *testing.T, served *fetchtest.Hub, want string) {
	t.Helper()
	statePackage(t, base, "0.9.0")
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	err := keep.Default(served.Server.URL).Save(keep.Entry{Pass: "p1", Login: "acme"})
	if err != nil {
		t.Fatal(err)
	}

	code, out := publishHere(t, flagYes, appDir)
	if code == exitOK || len(served.Uploads) != 0 {
		t.Fatal(code, len(served.Uploads), out)
	}

	said(t, out, "nothing was uploaded", siblingName+"@0.9.0", want)
}

func TestAForgedCheckpointStopsThePublish(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := listedHub(t)
	served.Mutate = func(path string, body []byte) []byte {
		if path != "/log/checkpoint" {
			return body
		}

		text := []byte(strings.TrimSuffix(string(body), "\n"))
		// A letter well inside the signature, past the key hint.
		at := len(text) - 10
		if text[at] == 'A' {
			text[at] = 'B'
		} else {
			text[at] = 'A'
		}

		return append(text, '\n')
	}

	publishListed(t, served, "verification failed: checkpoint signature")
}

func TestAChangedLogEntryStopsThePublish(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := listedHub(t)
	served.Mutate = func(path string, body []byte) []byte {
		if !strings.HasPrefix(path, "/log/entries/") {
			return body
		}

		return []byte(strings.Replace(string(body), `"size":`, `"size":1`, 1))
	}

	publishListed(t, served, "verification failed")
}

func TestAFilesHostThatDoesNotAnswerStopsThePublish(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := listedHub(t)
	inner := served.Server.Config.Handler
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if strings.HasPrefix(req.URL.Path, "/a/") {
				resp.WriteHeader(http.StatusServiceUnavailable)

				return
			}

			inner.ServeHTTP(resp, req)
		})

	publishListed(t, served, "run this again")
}

func TestABrokenSiblingNamesThePinThatGoesUp(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, broken := range []string{`{"name":"github.com/acme/zbase"}`, "{"} {
		served := listedHub(t)
		stated(t, served, "0.9.0")
		put(t, base+"/"+pack.ManifestFile, broken)

		said, err := stateSiblings(t.Context(), testEnv(nil), appDir)
		got := strings.Join(said, "\n")

		if err != nil || !strings.Contains(got, siblingName+" goes up at 0.9.0") ||
			strings.Contains(got, "without the dependency") {
			t.Fatal(broken, got, err)
		}
	}
}

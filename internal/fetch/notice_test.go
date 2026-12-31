package fetch_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/lock"
)

const feed = `{"advisories":[
{"id":"RTLY-1","name":"acme/lib","severity":"high","summary":"leaks the token",
"url":"https://example.org/1","versions":["1.0.0"]},
{"id":"RTLY-2","name":"acme/lib","severity":"low","summary":"old news","versions":["*"],"withdrawn":true},
{"id":"RTLY-3","name":"acme/lib","severity":"low","summary":"other version","versions":["2.0.0"]}]}`

func TestAuditReportsYankDeprecationAndAdvisory(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "", `{"github":"someone"}`)
	hub.Advisories = feed
	hub.Package = `{"deprecated":{"message":"moved","successor":"acme/new","index":3}}`
	hub.Mutate = func(path string, body []byte) []byte {
		if path != "/index/github.com/acme/lib" {
			return body
		}

		return []byte(strings.ReplaceAll(
			string(body), `"yanked":false`, `"yanked":true,"yank_reason":"broken build"`,
		))
	}

	file := lock.File{
		Packages: []lock.Package{
			{Name: acmeLib, Version: v100, SHA256: "", Publisher: "", Index: 0, Direct: false},
		},
	}

	found, err := hub.Client().Audit(context.Background(), file)
	if err != nil {
		t.Fatal(err)
	}

	if len(found) != 1 || len(found[0].Problems) != 3 {
		t.Fatalf("want one package with three problems, got %+v", found)
	}

	text := strings.Join(found[0].Problems, "\n")
	for _, want := range []string{
		"yanked: broken build", "deprecated: moved. Use github.com/acme/new instead.", "RTLY-1 (high)",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in %s", want, text)
		}
	}

	if strings.Contains(text, "RTLY-2") || strings.Contains(text, "RTLY-3") {
		t.Fatalf("withdrawn or other-version advisory listed: %s", text)
	}
}

func TestAnAdvisoryUnderTheOldNameTooIsListedOnce(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "", `{"github":"someone"}`)
	hub.Advisories = `{"advisories":[
{"id":"RTLY-1","name":"github.com/acme/lib","severity":"high","summary":"leaks","versions":["1.0.0"]},
{"id":"RTLY-1","name":"acme/lib","severity":"high","summary":"leaks","versions":["1.0.0"]}]}`

	notes, _, err := hub.Client().Notices(context.Background(), acmeLib, v100)
	if err != nil || len(notes) != 1 {
		t.Fatalf("want one line, got %v, %v", notes, err)
	}
}

const noAdvisories = `{"advisories":[]}`

func TestAuditIsCleanWhenNothingIsWrong(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "", `{"github":"someone"}`)
	hub.Advisories = noAdvisories

	file := lock.File{
		Packages: []lock.Package{
			{Name: acmeLib, Version: v100, SHA256: "", Publisher: "", Index: 0, Direct: false},
		},
	}

	found, err := hub.Client().Audit(context.Background(), file)
	if err != nil || len(found) != 0 {
		t.Fatalf("want clean, got %+v, %v", found, err)
	}

	notes, _, err := hub.Client().Notices(context.Background(), acmeLib, v100)
	if err != nil || len(notes) != 0 {
		t.Fatalf("unexpected notices %v, %v", notes, err)
	}
}

func TestANewestVersionForTheForkIsNamed(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "", `{"github":"someone"}`)
	hub.Advisories = noAdvisories
	hub.Package = `{"latest":"2.0.0","versions":[{"version":"2.0.0","fork":true},{"version":"1.0.0"}]}`

	notes, _, err := hub.Client().Notices(context.Background(), acmeLib, v100)
	if err != nil || len(notes) != 1 || !strings.Contains(notes[0], "2.0.0, is written for") {
		t.Fatalf("got %v, %v", notes, err)
	}
}

func TestAFailedRecheckIsAWarningNotAProblem(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "", `{"github":"someone"}`)
	hub.Advisories = noAdvisories
	hub.Package = `{"versions":[{"version":"1.0.0","disputed":"wrong claim","recheck":{"differs":2}}]}`

	file := lock.File{
		Packages: []lock.Package{
			{Name: acmeLib, Version: v100, SHA256: "", Publisher: "", Index: 0, Direct: false},
		},
	}

	found, err := hub.Client().Audit(context.Background(), file)
	if err != nil || len(found) != 1 || len(found[0].Problems) != 0 || len(found[0].Warnings) != 2 {
		t.Fatalf("want two warnings and no problem, got %+v, %v", found, err)
	}
}

func TestARefusedFeedIsNotReadAsNoAdvisories(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "", `{"github":"someone"}`)
	served := hub.Server.Config.Handler
	hub.Server.Config.Handler = http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v0/advisories" {
			resp.WriteHeader(http.StatusForbidden)

			return
		}

		served.ServeHTTP(resp, req)
	})

	_, _, err := hub.Client().Notices(context.Background(), acmeLib, v100)
	if !errors.Is(err, fetch.ErrNetwork) {
		t.Error("notices:", err)
	}

	_, err = hub.Client().Faults(context.Background(), acmeLib)
	if !errors.Is(err, fetch.ErrNetwork) {
		t.Error("faults:", err)
	}

	var file lock.File

	_, err = hub.Client().Audit(context.Background(), file)
	if !errors.Is(err, fetch.ErrRefused) {
		t.Error("audit:", err)
	}
}

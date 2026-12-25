package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

//nolint:paralleltest // t.Setenv
func TestPublishOffersBadgesForAFirstVersionOnly(t *testing.T) {
	const name = acmeWidgets

	for _, step := range []struct {
		versions    string
		inCI, shown bool
	}{
		{`{"version":"1.0.0"}`, false, true},
		{`{"version":"1.0.0"}`, true, false},
		{`{"version":"1.0.0"},{"version":"0.9.0"}`, false, false},
	} {
		site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			reply(t, w, `{"versions":[`+step.versions+`]}`)
		}))
		t.Cleanup(site.Close)
		t.Setenv("RTLY_HUB", site.URL)

		var out bytes.Buffer

		deps := testEnv(&out)
		deps.stdout, deps.client = &out, &hub.Client{Base: site.URL, HTTP: http.DefaultClient}

		rel := new(release)
		rel.version, rel.inCI = ver100, step.inCI

		sayBadges(t.Context(), deps, rel, name)

		if strings.Contains(out.String(), "/badge/"+name+"/tier.svg") != step.shown {
			t.Errorf("%s %v: %q", step.versions, step.inCI, out.String())
		}
	}
}

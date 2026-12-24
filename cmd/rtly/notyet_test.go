package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestInfoSaysNotCheckedYet(t *testing.T) { //nolint:paralleltest // t.Chdir and a hub
	libraries := make([]string, 12)
	for idx := range libraries {
		libraries[idx] = fmt.Sprintf(`{"name":"lib%02d","proved":0,"total":%d}`, idx, idx+1)
	}

	hub := fetchtest.NewWith(t, "acme", "anywhere", map[string]fetchtest.Release{
		anyVersion: {
			Claims: `{"properties":[{"covers":"lib00::read","status":"unchecked",` +
				`"statement":"ensures { true }"}]}`,
			Data: []byte("x"), Time: time.Time{},
		},
	})
	hub.Package = `{"latest":"` + anyVersion + `","versions":[{"version":"` + anyVersion +
		`","tier":"unchecked","via":"import","public_functions":3,"libraries":[` +
		strings.Join(libraries, ",") + `]}]}`
	runHub(t, hub)

	out := mustRun(t, cmdInfo, anyName, flagFunctions)
	for _, want := range []string{
		"  lib00: 1 property, not checked yet\n",
		"  lib09: 10 properties, not checked yet\n",
		"  and 2 more: rtly info --json lists them all\n",
		"  lib00::read: 1 property, not checked yet\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in %q", want, out)
		}
	}

	if strings.Contains(out, "lib10") || strings.Contains(out, " proved\n") {
		t.Errorf("out %q", out)
	}
}

func TestSearchSaysNotCheckedYet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		_, err := io.WriteString(resp, `{"total":1,"packages":[{"owner":"acme","name":"lib",`+
			`"latest":"1.0.0","contracts":"0 of 9 functions",`+
			`"properties":{"proved":0,"stated_only":31,"unproved":0}}]}`)
		if err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	out := mustRun(t, cmdSearch, "lib")
	if !strings.Contains(out, "    31 properties, not checked yet.\n") ||
		strings.Contains(out, "0 of 9") {
		t.Fatalf("out %q", out)
	}

	if out = mustRun(t, cmdSearch, "lib", "--json"); !strings.Contains(out, `"0 of 9 functions"`) {
		t.Fatalf("out %q", out)
	}
}

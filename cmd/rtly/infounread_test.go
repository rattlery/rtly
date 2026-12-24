package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInfoLeavesOutWhatAnUnreadPageWouldSay(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := oneHub(t)
	busyFor(t, served, "/never", "0", 0)
	front := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		resp.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(front.Close)
	t.Setenv("RTLY_HUB", front.URL)

	out := mustRun(t, cmdInfo, libName, flagJSON)
	has(t, out, `"name": "`+libName+`"`, "package page could not be read")

	for _, unknown := range []string{
		"holes", "axioms", "public_functions", "proved_contract_functions",
		"check_proved", "check_total", "yanked",
	} {
		if strings.Contains(out, `"`+unknown+`":`) && !strings.Contains(out, `"`+unknown+`": "`) {
			t.Errorf("%s is given though the page was not read:\n%s", unknown, out)
		}
	}
}

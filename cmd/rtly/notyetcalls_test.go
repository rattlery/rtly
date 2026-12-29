package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/calls"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	judging "github.com/rattlery/rtly/internal/judge"
)

func TestSearchFunctionsSaysNotCheckedYet(t *testing.T) {
	const hits = `{"total":3,"functions":[` +
		`{"package":"acme/lib","version":"1.0.0","function":"listed","status":"unchecked"},` +
		`{"package":"acme/lib","version":"1.0.0","function":"bare"},` +
		`{"package":"acme/ran","version":"1.0.0","function":"other"}]}`

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		body := hits

		if strings.HasSuffix(req.URL.Path, "acme/lib/1.0.0") {
			body = `{"claims":{"properties":[{"status":"unchecked"}]}}`
		} else if strings.HasSuffix(req.URL.Path, "acme/ran/1.0.0") {
			body = `{"claims":{"properties":[{"status":"proved"}]}}`
		}

		_, err := io.WriteString(resp, body)
		if err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	out := mustRun(t, cmdSearch, flagFunctions, "x")
	if strings.Count(out, "Proof: not checked yet.") != 2 ||
		!strings.HasSuffix(out, "other\n    Proof: not proved.\n") {
		t.Fatalf("out %q", out)
	}

	out = mustRun(t, cmdSearch, flagFunctions, "x", flagJSON)
	if !strings.Contains(out, `"unchecked"`) || strings.Contains(out, wordNotYet) {
		t.Fatalf("out %q", out)
	}
}

func TestAuditCallsSaysNotCheckedYet(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{ver100: {
		Time: time.Time{}, Claims: strings.NewReplacer(
			`"proved"`, `"unchecked"`, `"assumed"`, `"unchecked"`,
		).Replace(callsClaims),
		Data: fetchtest.TarFiles(t, "module a\n", "{}", map[string]string{calledFile: callsLib}),
	}})
	served.Advisories = noAdvisories
	runHub(t, served)
	mustRun(t, cmdAdd, "github.com/acme/lib")
	writeFile(t, "main.rt", callsApp)

	out := mustRun(t, cmdAudit, flagCalls)
	has(t, out,
		"github.com/acme/lib@1.0.0: 4 calls, contracts not checked yet\n",
		"  acme__lib::open  not checked yet  1      main.rt:5\n",
		"  acme__lib::sure  not checked yet  2      main.rt:3\n",
		"  acme__lib::bare  none             1      main.rt:6\n",
	)
	has(t, mustRun(t, cmdAudit, flagCalls, flagJSON), `"contract": "not proved"`)
}

func TestAuditCallsCountsWhatTheRecheckProves(t *testing.T) { //nolint:paralleltest // t.Chdir
	callsHub(t)

	var file claims.Claims

	err := json.Unmarshal([]byte(callsClaims), &file)
	if err != nil {
		t.Fatal(err)
	}

	found, err := calls.Scan(os.DirFS("."), []calls.Package{
		{Files: os.DirFS(".rtly/pkgs/" + libName + "/" + ver100), Name: libName, Version: ver100},
	})
	if err != nil {
		t.Fatal(err)
	}

	used := &found.Used[0]
	used.Judge(file.Properties)
	judging.CountRechecked(used, file.Properties, map[string]bool{"sure": true, "open": true})

	var out strings.Builder

	printCalls(env{stdout: &out}, &found) //nolint:exhaustruct_v5 // only prints

	has(t, out.String(),
		"github.com/acme/lib@1.0.0: 3 calls with a proved contract, 1 without\n",
		"  acme__lib::open  proved by re-check  1      main.rt:5\n",
		"  acme__lib::sure  proved              2      main.rt:3\n",
	)
}

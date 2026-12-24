package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/keep"
)

const (
	weakerThan = "drops or changes contracts of "
	nextPatch  = "1.0.1"
)

func claimsNaming(names ...string) string {
	rows := make([]string, len(names))
	for idx, name := range names {
		rows[idx] = fmt.Sprintf(`{"name":%q,"status":"proved","says":"holds"}`, name)
	}

	return `{"properties":[` + strings.Join(rows, ",") + `]}`
}

type weakerCase struct {
	earlier, version, claimed, want string
	silent                          bool
}

func TestPublishWarnsOnAWeakerPatch(t *testing.T) { //nolint:paralleltest // t.Setenv
	all := claimsNaming("a", "b", "c", "d", "e")
	one := claimsNaming("a")

	for name, test := range map[string]weakerCase{ //nolint:paralleltest // t.Setenv
		"patch": {
			ver100, nextPatch, one,
			"1.0.1 " + weakerThan + "1.0.0 (b, c, d and 1 more): 1.1.0 would fit", false,
		},
		"below 1.0":  {"0.1.0", "0.1.1", claimsNaming("a", "b", "c", "d"), "0.2.0 would fit", false},
		"right step": {ver100, "1.1.0", one, "", false},
		"stronger":   {ver100, nextPatch, claimsNaming("a", "b", "c", "d", "e", "f"), "", false},
		"equal":      {ver100, nextPatch, all, "", false},
		"first":      {ver200, nextPatch, one, "", false},
		"silent hub": {ver100, nextPatch, one, "", true},
	} {
		t.Run(name, func(t *testing.T) { publishWeaker(t, &test, all) })
	}
}

func publishWeaker(t *testing.T, test *weakerCase, before string) {
	t.Helper()
	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")

	off := newOffline(t)
	_, tar := makeArchive(t, off.archive, sigName, test.version)
	writeFile(t, filepath.Join(off.dir, initman.ClaimsFile), test.claimed)

	live := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		test.earlier: {Time: time.Now(), Claims: before, Data: tar},
	})
	if test.silent {
		hush(t, live)
	}

	pointAt(t, live)

	err := keep.Default(live.Server.URL).Save(keep.Entry{Pass: "p1", Login: ownerName})
	if err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{cmdPublish, flagArchive, off.archive, flagDryRun, flagJSON},
		{cmdPublish, flagArchive, off.archive, flagJSON},
	} {
		_, out, errText := runCLI(t, args...)

		warned := strings.Contains(out, weakerThan) && strings.Contains(out, test.want)
		if warned != (test.want != "") || test.want == "" && strings.Contains(errText, weakerThan) {
			t.Errorf("%v: out %q, err %q", args, out, errText)
		}
	}

	if len(live.Uploads) != 1 {
		t.Errorf("%d uploads", len(live.Uploads))
	}
}

// hush leaves every read of an earlier version unanswered.
func hush(t *testing.T, live *fetchtest.Hub) {
	t.Helper()

	served := live.Server.Config.Handler
	quiet := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, "/index/") {
			<-req.Context().Done()

			return
		}

		served.ServeHTTP(resp, req)
	}))
	t.Cleanup(quiet.Close)

	live.Server = quiet
}

func TestDryRunOfAFolderWarnsWhenAClaimIsGone(t *testing.T) { //nolint:paralleltest // t.Chdir
	dryProject(t)
	put(t, "rattlery.json", manifestText(t, sigName, nextPatch))
	put(t, "BUILD", "rattle_library(name = \"lib\", srcs = [\"src/lib.rt\"])\n")
	put(t, "src/lib.rt", "fn f(n: u64) -> u64 ensures { result ≡ n } { n }\n")

	live := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {
			Time: time.Now(), Claims: claimsNaming("lib::gone"),
			Data: fetchtest.TarWith(t, "module lib\n"),
		},
	})
	pointAt(t, live)

	_, out, errText := runCLI(t, cmdPublish, flagDryRun, flagJSON)
	if !strings.Contains(out, weakerThan+"1.0.0 (lib::gone): 1.1.0 would fit") {
		t.Fatalf("out %q, err %q", out, errText)
	}
}

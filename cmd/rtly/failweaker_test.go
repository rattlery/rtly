package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	coveredProved  = `{"properties":[{"name":"safe","status":"proved","covers":"acme__lib::sure"}]}`
	coveredAssumed = `{"properties":[{"name":"safe","status":"assumed","covers":"acme__lib::sure"}]}`
	gateOn         = "fail_on_weaker = true\n"
)

func weakerHub(t *testing.T) {
	t.Helper()

	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {
			Time:   time.Time{},
			Claims: coveredProved,
			Data:   fetchtest.TarWith(t, "module a\n"),
		},
		ver110: {
			Time:   time.Time{},
			Claims: coveredAssumed,
			Data:   fetchtest.TarWith(t, "module b\n"),
		},
	})
	runHub(t, served)
	mustRun(t, cmdAdd, libName+"@"+ver100)
	writeFile(t, "rtly.toml", "dependencies = [\""+libName+"\"]\n")
}

// exits returns both outputs, one after the other.
func exits(t *testing.T, want int, args ...string) string {
	t.Helper()

	code, out, errText := runCLI(t, args...)
	if code != want {
		t.Fatal(args, code, out, errText)
	}

	return out + errText
}

func firstLocked(t *testing.T, version string) {
	t.Helper()

	file, err := lock.Read(".")
	if err != nil || file.Packages[0].Version != version {
		t.Fatalf("%+v %v", file, err)
	}
}

func TestUpdateFailsOnWeakerOnlyWhenAsked(t *testing.T) { //nolint:paralleltest // t.Chdir
	weakerHub(t)

	out := exits(t, exitWeaker, cmdUpdate, flagDryRun, flagFailOnWeaker)
	has(t, out, "Weaker: github.com/acme/lib 1.0.0 to 1.1.0: "+
		"in acme__lib::sure: safe: proved before, now assumed")
	has(
		t,
		out,
		"--fail-on-weaker is on",
		"Nothing was changed",
		"rtly diff github.com/acme/lib 1.0.0 1.1.0",
	)
	firstLocked(t, ver100)

	lacks(t, mustRun(t, cmdUpdate, flagDryRun), "Weaker:")

	writeFile(t, "rtly.toml", "dependencies = [\""+libName+"\"]\n"+gateOn)

	out = exits(t, exitWeaker, cmdUpdate)
	has(t, out, "fail_on_weaker in rtly.toml is on", "rtly.lock already has the new versions")
	firstLocked(t, ver110)
	mustRun(t, cmdUpdate)
}

func TestUpdateGateInJSON(t *testing.T) { //nolint:paralleltest // t.Chdir
	weakerHub(t)

	out := exits(t, exitWeaker, cmdUpdate, flagFailOnWeaker, flagJSON)
	has(t, out, `"code": "weaker"`, `"exit": 8`, `"function": "acme__lib::sure"`, `"failed_on"`)
}

func TestDiffFailsOnWeakerOnlyWhenAsked(t *testing.T) {
	weakerHub(t)

	mustRun(t, cmdDiff, libName, ver100, ver110)
	mustRun(t, cmdDiff, libName, ver110, ver100, flagFailOnWeaker)

	for _, args := range [][]string{
		{cmdDiff, libName, ver100, ver110, flagFailOnWeaker},
		{cmdDiff, flagFailOnWeaker, libName, ver100, ver110},
		{cmdDiff, libName + "@" + ver100, ver110, flagFailOnWeaker},
	} {
		out := exits(t, exitWeaker, args...)
		has(t, out, "! safe: proved before, now assumed", "in acme__lib::sure")
		has(t, out, "stay on 1.0.0", "run again without --fail-on-weaker")
	}

	out := exits(t, exitWeaker, cmdDiff, libName, ver100, ver110, flagJSON, flagFailOnWeaker)
	has(t, out, `"code": "weaker"`, `"from": "1.0.0"`, `"changes"`)

	if strings.Count(out, "\n}\n") != 1 {
		t.Error("not one JSON object:", out)
	}

	writeFile(t, "old.json", coveredProved)
	writeFile(t, "new.json", coveredAssumed)
	mustRun(t, cmdDiff, flagClaims, "old.json", "new.json")
	exits(t, exitWeaker, cmdDiff, flagClaims, "old.json", "new.json", flagFailOnWeaker)

	writeFile(t, "rtly.toml", gateOn)
	put(t, filepath.Join("deep", "old.json"), coveredProved)
	put(t, filepath.Join("deep", "new.json"), coveredAssumed)
	t.Chdir("deep")

	out = exits(t, exitWeaker, cmdDiff, flagClaims, "old.json", "new.json")
	has(t, out, "set fail_on_weaker = false in rtly.toml")

	writeFile(t, filepath.Join("..", "rtly.toml"), gateOn+"nonsense\n")
	exits(t, exitUsage, cmdDiff, libName, ver100, ver110)
}

func TestAuditCallsFailsOnAnUnprovedCall(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := callsHub(t)

	mustRun(t, cmdAudit, flagCalls)
	exits(t, exitUsage, cmdAudit, flagFailOnWeaker)

	out := exits(t, exitWeaker, cmdAudit, flagCalls, flagFailOnWeaker)
	has(t, out,
		"Unproved: acme__lib::bare (github.com/acme/lib@1.0.0): none, first at main.rt:6",
		"Unproved: acme__lib::open (github.com/acme/lib@1.0.0): not proved, first at main.rt:5")
	lacks(t, out, "Unproved: acme__lib::sure")
	has(t, out, "--fail-on-weaker is on")

	writeFile(t, "rtly.toml", "dependencies = [\""+libName+"\"]\n"+gateOn)
	mustRun(t, cmdAudit)
	out = exits(t, exitWeaker, cmdAudit, flagCalls, flagJSON)
	has(t, out, `"code": "weaker"`, `"failed_on"`)

	writeFile(t, "main.rt", "use acme__lib::sure;\nfn main() {\n    sure();\n}\n")
	mustRun(t, cmdAudit, flagCalls)

	freshClone(t)

	out = exits(t, exitWeaker, cmdAudit, flagCalls)
	has(t, out, "is not installed, so its calls cannot be judged")

	served.Advisories = `{"advisories":[{"id":"RTLY-1","name":"github.com/acme/lib",` +
		`"severity":"high","versions":["1.0.0"]}]}`

	out = exits(t, exitRefused, cmdAudit, flagCalls)
	has(t, out, "Also: ")
}

type sentAgent struct{ got *string }

func (s sentAgent) RoundTrip(req *http.Request) (*http.Response, error) {
	*s.got = req.Header.Get("User-Agent")

	return httptest.NewRecorder().Result(), nil
}

func TestStatsSettingSendsTheVersionOnly(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AppData", dir)
	t.Setenv("HOME", dir)
	t.Setenv("RTLY_NO_STATS", "")
	t.Setenv("DO_NOT_TRACK", "")

	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}

	for text, short := range map[string]bool{"": false, "stats = true\n": false, "stats = false\n": true} {
		put(t, filepath.Join(config, noticeDir, "config.toml"), text)
		mustRun(t, cmdVersion)

		var sent string

		req, err := http.NewRequestWithContext(
			t.Context(),
			http.MethodGet,
			"https://api.rattlery.dev/x",
			http.NoBody,
		)
		if err != nil {
			t.Fatal(err)
		}

		resp, err := agent.Client(sentAgent{&sent}).Do(req)
		if err != nil {
			t.Fatal(err)
		}

		err = resp.Body.Close()
		if err != nil || strings.Contains(sent, "cmd=") == short {
			t.Errorf("%q: %q %v", text, sent, err)
		}

		if os.Getenv(agent.NoStatsEnv) != "" {
			t.Error("the run left the variable set")
		}
	}
}

func TestStatsSettingIsReadTolerantly(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]bool{
		"":                             true,
		"stats = false\n":              false,
		"stats = \"off\"\n":            false,
		"stats = false\nnot toml at {": false,
		"stats = \"yes\"\n":            true,
	} {
		dir := t.TempDir()
		put(t, filepath.Join(dir, noticeDir, "config.toml"), text)

		if got := userConfig(dir); got.stats != want {
			t.Error(text, got.stats, got.faults)
		}
	}
}

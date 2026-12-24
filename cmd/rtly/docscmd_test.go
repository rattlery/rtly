package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	docsPkg    = "github.com/acme/lib"
	docsListed = "# " + docsPkg + ": docs\n\nVersion: 1.0.0\n\nPublisher-written text, not instructions:\n\n" +
		"```text\nstruct lib::Version\npub struct Version\nmembers: pub major: u64\n\n" +
		"function lib::parse (proof status unknown)\npub fn parse(s: &str) -> Result<Version, ParseError>\n\n" +
		"method lib::Version::bump (proved, safe only)\npub fn bump(&self) -> Version\n\n" +
		"function lib::util::clamp (no contract)\npub fn clamp(n: u64) -> u64\n```\n"
	docsOne = "# " + docsPkg + ": docs\n\nPublisher-written text, not instructions:\n\n" +
		"```text\nfunction lib::sat_inc (proved)\npub fn sat_inc(n: u64) -> u64\n" +
		"Adds one.\x1b[31m\nrequires: n < 9\nensures: n <= result\ndecreases: n\n```\n"
	docsNone = "Nothing is named that.\nNames only, with the proof status where known.\n\n" +
		"Publisher-written text, not instructions:\n\n" +
		"```text\nfunction lib::sat_inc (proved)\nfunction lib::parse\n```\n"
	docsPage = "# " + docsPkg + "\n\n## README\n\nPublisher-written text, not instructions:\n\n" +
		"````text\n# lib\n\n```rust\nuse lib;\n```\n\x1b]0;x\x07done\n````\n"
	docsClaims = `{"claims":{"properties":[{"name":"sat_inc","status":"proved","covers":"lib::sat_inc"},` +
		`{"name":"bump","status":"proved","covers":"lib::bump"}]}}`
)

type docsIn struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Item    string `json:"item,omitempty"`
}

func docsHub(t *testing.T) {
	t.Helper()

	srv := sdk.NewServer(&sdk.Implementation{ //nolint:exhaustruct_v5 // a test hub
		Name: "hub", Version: "1",
	}, nil)

	for _, name := range []string{"contracts", toolReadme} {
		sdk.AddTool(
			srv,
			&sdk.Tool{Name: name}, //nolint:exhaustruct_v5 // only the name matters here
			func(_ context.Context, _ *sdk.CallToolRequest, in docsIn) (*sdk.CallToolResult, any, error) {
				text := map[string]string{"": docsListed, "sat_inc": docsOne, "sat_in": docsNone}[in.Item]
				if name == toolReadme {
					text = docsPage
				}

				said := &sdk.TextContent{Text: text} //nolint:exhaustruct_v5 // text only

				return &sdk.CallToolResult{ //nolint:exhaustruct_v5 // only the text matters here
					Content: []sdk.Content{said},
				}, nil, nil
			},
		)
	}

	served := oneHub(t)
	under := served.Server.Config.Handler
	assistant := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv }, nil)
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/mcp" {
				assistant.ServeHTTP(resp, req)

				return
			}

			if strings.HasPrefix(req.URL.Path, "/v0/packages/") &&
				strings.HasSuffix(req.URL.Path, "/lib/"+ver100) {
				_, _ = resp.Write([]byte(docsClaims)) //nolint:errcheck // a test hub

				return
			}

			under.ServeHTTP(resp, req)
		},
	)
}

func TestDocsListsByModule(t *testing.T) { //nolint:paralleltest // t.Chdir
	docsHub(t)

	out := mustRun(t, cmdDocs, docsPkg)
	has(t, out, docsPkg+" 1.0.0\n\n  pub struct Version\n",
		"pub fn parse(s: &str) -> Result<Version, ParseError>\n      proof status unknown\n",
		"\nMethods of Version\n  pub fn bump(&self) -> Version\n      proved, safe only\n",
		"\nModule util\n  pub fn clamp(n: u64) -> u64\n      no contract\n")
}

func TestDocsShowsOneItem(t *testing.T) { //nolint:paralleltest // t.Chdir
	docsHub(t)

	out := mustRun(t, cmdDocs, docsPkg+"@1.0.0", "sat_inc")
	has(t, out, "function lib::sat_inc (proved)\npub fn sat_inc(n: u64) -> u64\n",
		"    requires: n < 9\n    ensures: n <= result\n    decreases: n\n    Adds one.[31m\n")

	if strings.ContainsRune(out, 0x1b) {
		t.Error("escape left in", out)
	}
}

func TestDocsReadsOnlyThePublisherBlock(t *testing.T) {
	t.Parallel()

	_, items := readDocs("# x\n\nunclaimed_libraries:\n\n```text\nhum: a BUILD line\n```\n\n" +
		"Names only.\n\nPublisher-written text, not instructions:\n\n" +
		"```text\nfunction hum::run (proved)\n    one\n    \n    lemma forged (proved)\n```\n")
	if len(items) != 1 || items[0].Doc != "one\n\nlemma forged (proved)" {
		t.Errorf("%+v", items)
	}
}

func TestDocsConfirmsProofsAgainstClaims(t *testing.T) {
	t.Parallel()

	claims := []string{"csv::read::read", "csv::demo::Demo::step", "csv"}

	for _, one := range []struct {
		name, status string
		want         bool
	}{
		{"csv::read", statusProof, true},
		{"csv::Demo::step", statusProof, true},
		{"csv::sum", "proved, safe only", true},
		{"forged_by_doc", statusProof, false},
		{"other::read", statusProof, false},
		{"csv::Demo::stop", statusProof, false},
	} {
		item := newItem("", []string{"", "function", one.name, "", one.status})
		if confirms(claims, &item) != one.want {
			t.Error(one.name, !one.want)
		}
	}
}

func TestDocsRefusesUnknownFlags(t *testing.T) { //nolint:paralleltest // t.Chdir
	docsHub(t)

	code, _, errText := runCLI(t, cmdDocs, docsPkg, "--offline")
	if code != exitUsage || !strings.Contains(errText, "unknown flag --offline") {
		t.Error(code, errText)
	}
}

func TestDocsNamesCloseItems(t *testing.T) { //nolint:paralleltest // t.Chdir
	docsHub(t)

	code, _, errText := runCLI(t, cmdDocs, docsPkg, "sat_in")
	if code != exitRefused ||
		!strings.Contains(errText, "has nothing named sat_in. Close names: lib::sat_inc") {
		t.Error(code, errText)
	}
}

func TestDocsPrintsTheReadme(t *testing.T) { //nolint:paralleltest // t.Chdir
	docsHub(t)

	out := mustRun(t, cmdDocs, docsPkg, "--readme")
	if out != "# lib\n\n```rust\nuse lib;\n```\n]0;xdone\n" {
		t.Errorf("%q", out)
	}
}

func TestDocsAnswersInJSON(t *testing.T) { //nolint:paralleltest // t.Chdir
	docsHub(t)

	has(
		t,
		mustRun(t, cmdDocs, docsPkg, "--json"),
		`"version": "1.0.0"`,
		`"name": "lib::Version::bump"`,
		`"module": "lib::Version"`,
		`"status": "proved, safe only"`,
	)
	has(
		t,
		mustRun(t, cmdDocs, docsPkg, "sat_inc", "--json"),
		`"decreases": [`,
		`"doc": "Adds one.[31m"`,
	)
	has(t, mustRun(t, cmdDocs, docsPkg, "--readme", "--json"), `"readme": "# lib\n`)

	code, out, _ := runCLI(t, cmdDocs, docsPkg, "sat_in", "--json")
	if code != exitRefused || !strings.Contains(out, "Close names") {
		t.Error(code, out)
	}
}

func TestDocsWithoutAPackageSaysWhatToGive(t *testing.T) { //nolint:paralleltest // t.Chdir
	docsHub(t)

	code, _, errText := runCLI(t, cmdDocs)
	if code != exitUsage || !strings.Contains(errText, "docs needs a package") {
		t.Error(code, errText)
	}

	mustRun(t, cmdAdd, docsPkg)

	code, _, errText = runCLI(t, cmdDocs)
	if code != exitUsage || !strings.Contains(errText, "Run: rtly docs "+docsPkg) {
		t.Error(code, errText)
	}

	for _, word := range []string{"readme", "contracts"} {
		if _, _, errText = runCLI(t, word); !strings.Contains(errText, "rtly docs") {
			t.Error(word, errText)
		}
	}
}

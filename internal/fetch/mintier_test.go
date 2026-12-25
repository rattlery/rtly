package fetch_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/fetch"
)

const ciPublisher = `{"ci":"acme/lib","ref":"refs/tags/v1","sha":"abc"}`

func floorDir(t *testing.T, floor string) string {
	t.Helper()

	dir := t.TempDir()

	err := os.WriteFile(
		filepath.Join(dir, "rtly.toml"),
		[]byte("min_tier = \""+floor+"\"\n"),
		0o600,
	)
	if err != nil {
		t.Fatal(err)
	}

	return dir
}

func verdictLine(t *testing.T, version, sum string, proved bool) []byte {
	t.Helper()

	return methodLine(t, version, sum, proved, recheck.Method)
}

func methodLine(t *testing.T, version, sum string, proved bool, method int) []byte {
	t.Helper()

	verdict := recheck.Verdict{
		Kind: recheck.KindVerdict, Name: acmeLib, Version: version, SHA256: "sha256:" + sum,
		CompilerHash: "sha256:" + sum, ToolchainHash: "sha256:" + sum,
		Time: "2026-01-02T03:04:05Z", Method: method,
		Properties: []recheck.Property{{Name: "p", Proved: proved}},
	}

	line, err := verdict.Encode()
	if err != nil {
		t.Fatal(err)
	}

	return line
}

func checkerSigned(t *testing.T, signer hybrid.Signer, line []byte) string {
	t.Helper()

	envelope, err := hybrid.Seal(signer, hybrid.ContextStatement, line)
	if err != nil {
		t.Fatal(err)
	}

	return string(line) + "\n" + string(envelope) + "\n"
}

// The pointer and the log entry are the hub's word, so both already state a match.
func recheckedSite(t *testing.T) *rootSite {
	t.Helper()

	site := newRootSite(t)
	site.hub = importedHub(t, "", ciPublisher)
	site.body = site.sign(t, 1)
	index := site.hub.Append(t, fmt.Sprintf(
		`{"kind":"recheck","name":%q,"version":%q,"sha256":%q,"result":"match","total":1}`,
		acmeLib, v100, site.hub.Sum,
	))
	site.hub.Package = fmt.Sprintf(
		`{"versions":[{"version":%q,"recheck":{"log_index":%d}}]}`, v100, index,
	)

	return site
}

func TestMinTierReCheckedNeedsALoggedMatch(t *testing.T) {
	t.Parallel()

	site := recheckedSite(t)
	site.hub.Verdict = checkerSigned(t, site.checker, verdictLine(t, v100, site.hub.Sum, true))
	site.hub.Package = fmt.Sprintf(
		`{"versions":[{"version":%q,"recheck":{"log_index":%d}}]}`, v100, site.hub.Index,
	)

	err := add(t, site.client(t), floorDir(t, "re-checked"))
	if fetch.ExitCode(err) != fetch.ExitRefused {
		t.Fatalf("the hub's word alone met re-checked: %v", err)
	}
}

func TestMinTierReCheckedAcceptsTheCheckersVerdict(t *testing.T) {
	t.Parallel()

	site := recheckedSite(t)
	site.hub.Verdict = checkerSigned(t, site.checker, verdictLine(t, v100, site.hub.Sum, true))

	err := add(t, site.client(t), floorDir(t, "re-checked"))
	if err != nil {
		t.Fatal(err)
	}
}

func TestMinTierReCheckedTakesAPartialPageWithAWarning(t *testing.T) {
	t.Parallel()

	for shown, warned := range map[string]int{"partial": 1, "proved": 0, "": 0} {
		var warnings strings.Builder

		site := recheckedSite(t)
		site.hub.Verdict = checkerSigned(t, site.checker, verdictLine(t, v100, site.hub.Sum, true))
		site.hub.Package = strings.Replace(
			site.hub.Package, `"recheck"`, `"tier":"`+shown+`","recheck"`, 1)
		client := site.client(t)
		client.Warnings = &warnings

		err := add(t, client, floorDir(t, "re-checked"))
		if err != nil {
			t.Fatal(shown, err)
		}

		want := acmeLib + "@" + v100 + ": every listed claim was proved again, but rattlery.dev " +
			"shows this version as Partial. It was added. https://rattlery.dev/packages/" + acmeLib
		if strings.Count(warnings.String(), want) != warned {
			t.Error(shown, warnings.String())
		}
	}
}

func TestMinTierReCheckedWarnsWhenNoVerdictIsSigned(t *testing.T) {
	t.Parallel()

	var warnings strings.Builder

	site := recheckedSite(t)
	client := site.client(t)
	client.Warnings = &warnings

	err := add(t, client, floorDir(t, "re-checked"))
	if fetch.ExitCode(err) != fetch.ExitRefused ||
		!strings.Contains(err.Error(), "is tier ci-built") {
		t.Fatalf("got %v", err)
	}

	want := "has no signed verdict, so it counts as not re-checked"
	if !strings.Contains(warnings.String(), want) {
		t.Fatalf("warnings: %q", warnings.String())
	}
}

func TestMinTierReCheckedRefusesAnyOtherVerdict(t *testing.T) {
	t.Parallel()

	other := strings.Repeat("2", 64)

	for name, served := range map[string]func(*testing.T, *rootSite) string{
		"signed by another key": func(t *testing.T, site *rootSite) string {
			t.Helper()

			return checkerSigned(t, generateSigner(t), verdictLine(t, v100, site.hub.Sum, true))
		},
		"a broken signature": func(t *testing.T, site *rootSite) string {
			t.Helper()

			return string(verdictLine(t, v100, site.hub.Sum, true)) + "\nnot a signature\n"
		},
		"signed by the hub key": func(t *testing.T, site *rootSite) string {
			t.Helper()

			return site.hub.Signed(t, verdictLine(t, v100, site.hub.Sum, true))
		},
		"another version": func(t *testing.T, site *rootSite) string {
			t.Helper()

			return checkerSigned(t, site.checker, verdictLine(t, "9.9.9", site.hub.Sum, true))
		},
		"another archive": func(t *testing.T, site *rootSite) string {
			t.Helper()

			return checkerSigned(t, site.checker, verdictLine(t, v100, other, true))
		},
		"an older checking method": func(t *testing.T, site *rootSite) string {
			t.Helper()

			line := methodLine(t, v100, site.hub.Sum, true, recheck.Method-1)

			return checkerSigned(t, site.checker, line)
		},
		"not all proved": func(t *testing.T, site *rootSite) string {
			t.Helper()

			return checkerSigned(t, site.checker, verdictLine(t, v100, site.hub.Sum, false))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			site := recheckedSite(t)
			site.hub.Verdict = served(t, site)

			err := add(t, site.client(t), floorDir(t, "re-checked"))
			if fetch.ExitCode(err) != fetch.ExitRefused ||
				!strings.Contains(err.Error(), "does not meet re-checked") {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestMinTierJudgesTheLoggedPublisherNotTheHubRow(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "", ciPublisher)

	_, err := hub.Client().Add(context.Background(), floorDir(t, "ci-built"), acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	_, err = importedHub(t, "", `{"github":"someone"}`).Client().
		Add(context.Background(), floorDir(t, "ci-built"), acmeLib)
	if fetch.ExitCode(err) != fetch.ExitRefused {
		t.Fatalf("a login publish met ci-built: %v", err)
	}
}

func TestMinTierReCheckedSaysAPartlyProvedReason(t *testing.T) {
	t.Parallel()

	site := recheckedSite(t)
	site.hub.Verdict = checkerSigned(t, site.checker, verdictLine(t, v100, site.hub.Sum, false))

	err := add(t, site.client(t), floorDir(t, "re-checked"))
	if fetch.ExitCode(err) != fetch.ExitRefused ||
		!strings.Contains(err.Error(), "some properties are not proved") {
		t.Fatalf("got %v", err)
	}
}

func TestProvedByRecheckNeedsTheCheckersSignature(t *testing.T) {
	t.Parallel()

	site := recheckedSite(t)

	spec, err := fetch.ParseSpec(acmeLib + "@" + v100)
	if err != nil {
		t.Fatal(err)
	}

	var got fetch.Result

	got.SHA256 = site.hub.Sum
	line := verdictLine(t, v100, site.hub.Sum, true)

	for signer, want := range map[hybrid.Signer]bool{site.checker: true, generateSigner(t): false} {
		site.hub.Verdict = checkerSigned(t, signer, line)

		proved, err := site.client(t).ProvedByRecheck(context.Background(), t.TempDir(), spec, &got)
		if err != nil || proved["p"] != want {
			t.Fatalf("proved %v %v, want %v", proved, err, want)
		}
	}
}

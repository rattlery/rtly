package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/pack"
)

func writeFile(t *testing.T, name, text string) {
	t.Helper()

	err := os.WriteFile(name, []byte(text), 0o600) //nolint:gosec // a test folder
	if err != nil {
		t.Fatal(err)
	}
}

func runCLI(
	t *testing.T,
	args ...string,
) (code int, out, errText string) { //nolint:nonamedreturns // names document three results
	t.Helper()

	return runCLIIn(context.Background(), t, args...)
}

func runCLIIn(
	ctx context.Context,
	t *testing.T,
	args ...string,
) (code int, out, errText string) { //nolint:nonamedreturns // names document three results
	t.Helper()

	var stdout, stderr bytes.Buffer

	code = run(ctx, args, strings.NewReader(""), &stdout, &stderr)

	return code, stdout.String(), stderr.String()
}

func TestHelpForms(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{}, {cmdHelp}, {"-h"}, {"--help"}} {
		code, out, _ := runCLI(t, args...)
		if code != exitOK || !strings.Contains(out, "Find and add:") ||
			!strings.Contains(out, "rtly help commands") || strings.Count(out, "\n") > 32 {
			t.Errorf("%v: code %d, out %q", args, code, out)
		}
	}
}

func TestHelpShortListsFlagsAndLongPointsAtTopics(t *testing.T) {
	t.Parallel()

	for _, entry := range docs() {
		for _, line := range flagLines(&entry) {
			if strings.HasSuffix(line, " ") {
				t.Errorf("%s: a flag has no text: %q", entry.name, line)
			}
		}
	}

	_, short, _ := runCLI(t, cmdAdd, "--help")
	_, long, _ := runCLI(t, cmdHelp, cmdAdd)

	if !strings.Contains(short, "\n  --json ") || strings.Contains(short, "Exit codes:") ||
		!strings.Contains(long, "rtly help json") || strings.Contains(long, jsonNote()) {
		t.Errorf("short %q long %q", short, long)
	}
}

func TestHelpAcceptsExtraWordsAndTopics(t *testing.T) {
	t.Parallel()

	_, short, _ := runCLI(t, cmdAdd, "--help")

	code, out, errText := runCLI(t, cmdHelp, cmdAdd, "extra")
	if code != exitOK || !strings.Contains(out, "Usage: rtly add") ||
		!strings.Contains(errText, "extra") {
		t.Error(code, out, errText)
	}

	_, out, _ = runCLI(t, "--help", cmdAdd)
	if out != short {
		t.Errorf("--help add: %q", out)
	}

	for _, topic := range topicNames() {
		code, out, errText = runCLI(t, cmdHelp, topic)
		if code != exitOK || out == "" || errText != "" {
			t.Error(topic, code, out, errText)
		}
	}
}

func TestCommandHelp(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{cmdAdd, "--help"}, {cmdHelp, cmdAdd}, {cmdAdd, "-h"}} {
		code, out, _ := runCLI(t, args...)
		if code != exitOK ||
			!strings.Contains(out, "Usage: rtly add <github.com/owner/name[@version|@range]>") {
			t.Errorf("%v: code %d, out %q", args, code, out)
		}
	}
}

func TestVersionFlags(t *testing.T) {
	t.Parallel()

	for _, flag := range []string{"--version", "-V"} {
		code, out, _ := runCLI(t, flag)
		if code != exitOK || !strings.HasPrefix(out, "rtly ") {
			t.Errorf("%s: code %d, out %q", flag, code, out)
		}
	}
}

func TestUnknownCommand(t *testing.T) {
	t.Parallel()

	code, out, errText := runCLI(t, "fetc")
	if code != exitUsage || out != "" || !strings.Contains(errText, `Did you mean "fetch"`) {
		t.Errorf("code %d, out %q, err %q", code, out, errText)
	}

	_, _, errText = runCLI(t, "zzzzzzzz")
	if strings.Contains(errText, "Did you mean") {
		t.Errorf("unexpected suggestion: %q", errText)
	}
}

func TestMissingArguments(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		cmdAdd:  "add needs a package",
		cmdYank: "yank needs a package and version",
	}

	for name, want := range tests {
		code, _, errText := runCLI(t, name)
		if code != exitUsage || !strings.Contains(errText, want) {
			t.Errorf("%s: code %d, err %q", name, code, errText)
		}
	}

	code, _, errText := runCLI(t, "yank", "github.com/foo/bar")
	if code != exitUsage || !strings.Contains(errText, "yank needs a version") {
		t.Errorf("code %d, err %q", code, errText)
	}

	code, _, errText = runCLI(t, "yank", "github.com/foo/bar@1.0")
	if code != exitUsage || !strings.Contains(errText, "not a version") {
		t.Errorf("code %d, err %q", code, errText)
	}
}

func TestHubStatusWording(t *testing.T) { //nolint:paralleltest // env
	tests := []struct {
		want   string
		status int
		code   int
	}{
		{status: http.StatusNotFound, want: "github.com/foo/bar does not exist", code: exitRefused},
		{status: http.StatusTooManyRequests, want: "wait", code: exitNetwork},
		{status: http.StatusInternalServerError, want: "the hub had a problem", code: exitNetwork},
	}

	for _, test := range tests {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(test.status)
		}))

		t.Setenv("RTLY_HUB", srv.URL)
		t.Chdir(t.TempDir())

		code, _, errText := runCLI(t, cmdAdd, "github.com/foo/bar")

		srv.Close()

		if code != test.code || !strings.Contains(errText, test.want) {
			t.Errorf("%d: code %d, err %q", test.status, code, errText)
		}
	}
}

func TestBusyThenOKSucceeds(t *testing.T) {
	var calls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			resp.WriteHeader(http.StatusTooManyRequests)

			return
		}

		resp.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	code, _, errText := runCLI(t, cmdAdd, "github.com/foo/bar")
	if calls.Load() < 2 || code != exitRefused || !strings.Contains(errText, "does not exist") {
		t.Errorf("calls %d, code %d, err %q", calls.Load(), code, errText)
	}
}

func TestRepeatedBusyGivesUpRetryLater(t *testing.T) {
	var calls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		resp.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	t.Setenv("RTLY_HUB", srv.URL)
	t.Chdir(t.TempDir())

	code, _, errText := runCLI(t, cmdAdd, "github.com/foo/bar")
	if code != exitNetwork || calls.Load() < 2 || !strings.Contains(errText, "busy") {
		t.Errorf("calls %d, code %d, err %q", calls.Load(), code, errText)
	}
}

func TestUnreachableWording(t *testing.T) {
	t.Setenv("RTLY_HUB", "http://127.0.0.1:1")
	t.Chdir(t.TempDir())

	for _, args := range [][]string{{cmdAdd, fooBar}} {
		_, out, errText := runCLI(t, args...)

		got := out + errText
		if !strings.Contains(got, "cannot reach the hub at 127.0.0.1:1") ||
			!strings.Contains(got, "rtly doctor") {
			t.Errorf("%v: %q", args, got)
		}
	}

	_, out, _ := runCLI(t, cmdDoctor)
	if !strings.Contains(out, "cannot reach the hub at 127.0.0.1:1") ||
		strings.Contains(out, "run rtly doctor") {
		t.Errorf("doctor: %q", out)
	}
}

func TestEmptyFolder(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, args := range [][]string{
		{cmdFetch},
		{cmdAudit},
		{cmdOutdated},
		{cmdSBOM},
		{cmdRemove, fooBar},
		{cmdWhy, fooBar},
	} {
		code, _, errText := runCLI(t, args...)
		if code != exitUsage || !strings.Contains(errText, "no rtly.lock in ") {
			t.Errorf("%v: code %d, err %q", args, code, errText)
		}
	}
}

func TestRefusedArgumentsSayWhy(t *testing.T) {
	t.Chdir(t.TempDir())

	for want, args := range map[string][]string{
		"unknown flag --limits, did you mean --limit?": {cmdSearch, "--limits", "1", "json"},
		"unknown flag --chekk, did you mean --check?":  {cmdLock, "--chekk"},
		"rtly info did nothing":                        {cmdInfo, "json"},
		"rtly list shows":                              {"ls"},
		"rtly fetch installs":                          {wordInstall},
		"is not a full name":                           {cmdAdd, libName, "nonsense"},
		"rtly.toml is malformed: line 1":               {cmdAdd, libName},
	} {
		if args[0] == cmdAdd && len(args) == 2 {
			writeFile(t, "rtly.toml", "nonsense\n")
		}

		code, _, errText := runCLI(t, args...)
		if code != exitUsage || !strings.Contains(errText, want) {
			t.Errorf("%v: code %d, err %q", args, code, errText)
		}
	}
}

func TestUseHintNamesTheDepsLine(t *testing.T) {
	t.Chdir(t.TempDir())

	dir := filepath.Join(".rtly", "pkgs", "github.com", "acme", "lib", ver100)

	err := os.MkdirAll(dir, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, "MODULE.bazel", "module(name = \"x\")\n")
	writeFile(t, filepath.Join(dir, "BUILD.bazel"),
		"rattle_library(\n    name = \"lib\",\n)\n\nrattle_library(\n    name = \"note\",\n)\n")
	writeFile(t, buildBazel,
		"rattle_binary(\n    name = \"x\",\n    deps = [\"@rattle//library/std\"],\n)\n")

	var out bytes.Buffer

	printUseHint(
		env{stdin: nil, stdout: &out, errlog: nil, client: nil, canPublish: false, progress: nil},
		&fetch.Result{
			Name: libName, Version: ver100, SHA256: "", Publisher: "", Index: 0, Direct: true,
			Tier: "", Imported: false, TrustTier: "",
		},
	)

	said := out.String()
	if !strings.Contains(
		said,
		`next to the deps it already has: "@rtly_github.com_acme_lib//:lib", `,
	) ||
		strings.Contains(said, "deps = [") {
		t.Errorf("%q", said)
	}
}

func TestVerifyNotInstalled(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)

	lockText := "[[package]]\nname = \"github.com/foo/bar\"\nversion = \"1.0.0\"\nsha256 = \"sha256:" +
		strings.Repeat(
			"a",
			64,
		) + "\"\nindex = 1\n"
	writeFile(t, "rtly.lock", lockText)

	code, _, errText := runCLI(t, "verify")
	if code != exitMissing ||
		!strings.Contains(errText, "github.com/foo/bar@1.0.0 is not installed: run rtly fetch") {
		t.Errorf("code %d, err %q", code, errText)
	}
}

func TestPublishChecksPlatformFirst(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "MODULE.bazel",
		"local_path_override(module_name = \"rattle\", path = \""+claims.Link+"\")\n")

	_, err := prepare(t.Context(), testEnv(&bytes.Buffer{}), nowhere())
	if !errors.Is(err, errUnsupported) {
		t.Errorf("err %v", err)
	}
}

func nowhere() *publishOpts {
	return &publishOpts{
		bundle: nil, dir: "nonexistent", confirm: "", yes: false, inCI: false, dryRun: false,
	}
}

func TestPublishChecksFolder(t *testing.T) {
	t.Chdir(t.TempDir())

	deps := testEnv(&bytes.Buffer{})
	deps.canPublish = true

	_, err := prepare(t.Context(), deps, nowhere())
	if !errors.Is(err, pack.ErrNoManifest) {
		t.Errorf("err %v", err)
	}
}

func TestVerifyWithoutALockFileSaysSo(t *testing.T) {
	t.Chdir(t.TempDir())

	code, _, errText := runCLI(t, cmdVerify)
	if code != exitUsage || !strings.Contains(errText, "no rtly.lock in ") ||
		strings.Contains(errText, "bad package spec") {
		t.Fatalf("exit %d: %s", code, errText)
	}
}

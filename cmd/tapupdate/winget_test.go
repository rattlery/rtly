package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
)

const oldManifest = `PackageIdentifier: Rattlery.rtly
PackageVersion: 1.0.0
ReleaseDate: 2026-12-24
LicenseUrl: https://github.com/rattlery/rtly/blob/v1.0.0/LICENSE
InstallerUrl: https://github.com/rattlery/rtly/releases/download/v1.0.0/rtly_windows_amd64.zip
InstallerSha256: 9BF26BE0243B10070F1A1334AB9D5017D50D734E844B48721112C7A6DF81392B
ManifestType: installer
ManifestVersion: 1.28.0
`

const prTemplate = `<!-- PR Title Format -->

## Description
<!-- Describe what this PR changes. -->

- [ ] Signed the Contributor License Agreement
- [ ] Linked to an issue
  <!-- Example -->
  - Resolves #[Issue Number]
- [ ] Checked that there aren't other open pull requests
- [ ] This PR only modifies one (1) manifest
- [ ] Validated manifest locally
- [ ] Tested manifest locally with x
- [ ] Manifest conforms to the [1.28 schema](x)
`

type wingetFake struct {
	assets          map[string][]byte
	state, versions string
	open, tested    string
	verified        string
	calls           []string
}

func (f *wingetFake) run(_ context.Context, args ...string) ([]byte, error) {
	call := strings.Join(args, " ")
	f.calls = append(f.calls, call)

	answers := []struct{ part, reply string }{
		{"release view", f.state},
		{"PULL_REQUEST_TEMPLATE.md", prTemplate},
		{"/rtly/1.0.0/", oldManifest},
		{"/rtly/1.0.0 --jq", "Rattlery.rtly.installer.yaml\n"},
		{"/Rattlery/rtly --jq", f.versions},
		{"pr list", f.open},
		{"run view", f.tested},
		{"/commits/abc --jq .commit.verification", f.verified},
	}

	if args[0] == "release" && args[1] == "download" {
		return f.assets[args[6]], nil
	}

	for _, answer := range answers {
		if strings.Contains(call, answer.part) {
			return []byte(answer.reply), nil
		}
	}

	return []byte("abc\n"), nil
}

func releasedZip(t *testing.T) (*wingetFake, []hybrid.PublicKey) {
	t.Helper()

	_, signer, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	sum := sha256.Sum256([]byte("zip"))
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + windows + "\n")

	sig, err := release.Sign(signer, tag, sums)
	if err != nil {
		t.Fatal(err)
	}

	return &wingetFake{
		assets: map[string][]byte{
			"checksums.txt":     sums,
			"checksums.txt.sig": sig,
			windows:             []byte("zip"),
		},
		state:    `{"isDraft":false,"isPrerelease":false,"publishedAt":"2026-12-30T13:43:47Z"}`,
		versions: "0.9.0\n1.0.0\n",
		open:     "",
		tested:   "",
		verified: "true\n",
		calls:    nil,
	}, []hybrid.PublicKey{signer.Public()}
}

func offering(
	t *testing.T, fake *wingetFake, keys []hybrid.PublicKey, extra ...string,
) (string, error) {
	t.Helper()

	var out bytes.Buffer

	validated := func(context.Context, string) (bool, error) { return true, nil }
	sign := func(context.Context, string, string, string, string) (signedCommit, error) {
		return signedCommit{sha: "abc", date: "2026-12-30T00:00:00Z", signature: "SIGNED"}, nil
	}
	err := winget(
		t.Context(),
		append([]string{tag}, extra...),
		&wingetTools{fake.run, validated, sign, &out},
		keys,
	)

	return out.String(), err
}

func opensPull(call string) bool { return strings.HasPrefix(call, "pr create") }

func writes(call string) bool {
	return opensPull(call) || strings.Contains(call, "repos/Aureliolo/")
}

func namesOnly(calls []string, out, folder string) bool {
	return !slices.ContainsFunc(calls, writes) && strings.Contains(out, folder) &&
		strings.Contains(out, "body.md") &&
		!strings.Contains(out, "- [")
}

func TestWingetDryRunWritesTheNewManifestAndPushesNothing(t *testing.T) {
	t.Parallel()

	fake, keys := releasedZip(t)
	folder := t.TempDir()

	out, err := offering(t, fake, keys, "--dry-run", folder)
	if err != nil || !namesOnly(fake.calls, out, folder) {
		t.Fatalf("%v %q %s", err, fake.calls, out)
	}

	sum := sha256.Sum256([]byte("zip"))
	want := strings.NewReplacer(
		"1.0.0", "1.2.3", "2026-12-24", "2026-12-30",
		"9BF26BE0243B10070F1A1334AB9D5017D50D734E844B48721112C7A6DF81392B",
		strings.ToUpper(hex.EncodeToString(sum[:])),
	).Replace(oldManifest)

	got, err := os.ReadFile(filepath.Join(folder, //nolint:gosec // a temporary file
		filepath.FromSlash(manifests), "1.2.3", "Rattlery.rtly.installer.yaml"))
	if err != nil || string(got) != want {
		t.Fatalf("%v %s", err, got)
	}

	body, err := os.ReadFile(filepath.Join(folder, "body.md")) //nolint:gosec // a temporary file
	if err != nil {
		t.Fatal(err)
	}

	for _, line := range []string{
		"from 1.0.0 to 1.2.3", "- [x] Signed", "- [ ] Linked", "- [x] Checked", "- [x] This PR",
		"- [x] Validated", "- [ ] Tested", "- [x] Manifest conforms",
	} {
		if !strings.Contains(string(body), line) {
			t.Errorf("body lacks %q: %s", line, body)
		}
	}

	if strings.Contains(string(body), "<!--") || strings.Contains(string(body), "Issue Number") {
		t.Errorf("template leftovers: %s", body)
	}
}

func TestWingetOpensAPullRequestOnlyWithSubmit(t *testing.T) {
	t.Parallel()

	for _, extra := range [][]string{nil, {"--submit"}} {
		fake, keys := releasedZip(t)

		out, err := offering(t, fake, keys, extra...)
		if err != nil {
			t.Fatal(err)
		}

		pushed := slices.ContainsFunc(fake.calls, func(call string) bool {
			return strings.Contains(
				call,
				"repos/Aureliolo/winget-pkgs/git/refs -f ref=refs/heads/rattlery.rtly-1.2.3",
			)
		})

		if !pushed || slices.ContainsFunc(fake.calls, opensPull) != (extra != nil) ||
			!strings.Contains(out, "Title: Update: Rattlery.rtly to 1.2.3\n") {
			t.Errorf("%v: %q %s", extra, fake.calls, out)
		}
	}
}

func TestWingetTicksTestedOnlyForASuccessfulRunOfThisVersion(t *testing.T) {
	t.Parallel()

	const address = "https://github.com/rattlery/rtly/actions/runs/42"

	passed := `{"conclusion":"success","displayTitle":"winget 1.2.3",` +
		`"event":"workflow_dispatch","workflowName":"winget"}`

	for name, item := range map[string]struct {
		want     error
		url, run string
	}{
		"passed":           {nil, address, passed},
		"failed":           {errUntested, address, strings.Replace(passed, "success", "failure", 1)},
		"another version":  {errUntested, address, strings.Replace(passed, "1.2.3", "1.2.2", 1)},
		"another workflow": {errUntested, address, strings.Replace(passed, `"winget"`, `"CI"`, 1)},
		"another repo":     {errUntested, "https://github.com/someone/rtly/actions/runs/42", passed},
	} {
		fake, keys := releasedZip(t)
		fake.tested = item.run

		out, err := offering(t, fake, keys, "--submit", "--tested-run", item.url)
		ticked := strings.Contains(out, "- [x] Tested") &&
			strings.Contains(out, "nobody can answer it there: "+address) &&
			strings.Count(out, " (on the GitHub hosted runner above)\n") == 2 &&
			!strings.Contains(out, "did not try")

		if !errors.Is(err, item.want) || ticked != (item.want == nil) ||
			slices.ContainsFunc(fake.calls, writes) != (item.want == nil) {
			t.Errorf("%s: %v %q %s", name, err, fake.calls, out)
		}
	}
}

func TestWingetOpensNoPullRequestForAnUnverifiedCommit(t *testing.T) {
	t.Parallel()

	fake, keys := releasedZip(t)
	fake.verified = "false\n"

	_, err := offering(t, fake, keys, "--submit")
	sent := slices.ContainsFunc(fake.calls, func(call string) bool {
		return strings.Contains(call, "git/commits --jq .sha") &&
			strings.Contains(call, "signature=SIGNED") &&
			strings.Contains(call, "author[email]="+mail) &&
			strings.Contains(call, "committer[name]="+committer)
	})

	if !errors.Is(err, errUnverified) || !sent || slices.ContainsFunc(fake.calls, opensPull) {
		t.Fatalf("%v %q", err, fake.calls)
	}
}

func TestWingetRefuses(t *testing.T) {
	t.Parallel()

	for name, item := range map[string]struct {
		change func(*wingetFake)
		want   error
	}{
		"a draft":            {func(f *wingetFake) { f.state = `{"isDraft":true}` }, errUnreleased},
		"the same version":   {func(f *wingetFake) { f.versions = "1.2.3\n" }, errNotNewer},
		"an older version":   {func(f *wingetFake) { f.versions = "1.10.0\n" }, errNotNewer},
		"an open pull":       {func(f *wingetFake) { f.open = "Update: Rattlery.rtly to 1.2.3 url\n" }, errOpen},
		"another zip":        {func(f *wingetFake) { f.assets[windows] = []byte("other") }, errZip},
		"unsigned checksums": {func(f *wingetFake) { f.assets["checksums.txt.sig"] = nil }, release.ErrInvalid},
	} {
		fake, keys := releasedZip(t)
		item.change(fake)

		_, err := offering(t, fake, keys, "--submit")
		if !errors.Is(err, item.want) || slices.ContainsFunc(fake.calls, writes) {
			t.Errorf("%s: %v %q", name, err, fake.calls)
		}
	}
}

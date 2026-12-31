package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
)

const oldManifest = `PackageIdentifier: Rattlery.rtly
PackageVersion: 1.0.0
ReleaseDate: 2026-12-24
LicenseUrl: https://github.com/rattlery/rtly/blob/v1.0.0/LICENSE
Installers:
- Architecture: x64
  InstallerUrl: https://github.com/rattlery/rtly/releases/download/v1.0.0/rtly_windows_amd64.zip
  InstallerSha256: 9BF26BE0243B10070F1A1334AB9D5017D50D734E844B48721112C7A6DF81392B
ManifestType: installer
ManifestVersion: 1.28.0
`

const oldLocale = `PackageIdentifier: Rattlery.rtly
PackageVersion: 1.0.0
Description: one line
Tags:
- cli
ReleaseNotesUrl: https://github.com/rattlery/rtly/releases/tag/v1.0.0
ManifestType: defaultLocale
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

const address = "https://github.com/rattlery/rtly/actions/runs/42"

type wingetFake struct {
	assets                    map[string][]byte
	signer                    hybrid.Signer
	state, versions, open     string
	account, verified, viewed string
	own                       string
	calls                     []string
}

func (f *wingetFake) run(_ context.Context, args ...string) ([]byte, error) {
	call := strings.Join(args, " ")
	f.calls = append(f.calls, call)

	answers := []struct{ part, reply string }{
		{"release view", f.state},
		{"api user", f.account + "\n"},
		{"pulls?state=open&head=", f.own},
		{"PULL_REQUEST_TEMPLATE.md", prTemplate},
		{"/rtly/1.0.0/Rattlery.rtly.installer.yaml", oldManifest},
		{"/rtly/1.0.0/Rattlery.rtly.locale.en-US.yaml", oldLocale},
		{"/rtly/1.0.0 --jq", "Rattlery.rtly.installer.yaml\nRattlery.rtly.locale.en-US.yaml\n"},
		{"/Rattlery/rtly --jq", f.versions},
		{"pr list", f.open},
		{"pr view", f.viewed},
		{"pr create", "https://github.com/microsoft/winget-pkgs/pull/7\n"},
		{"/forks ", f.account + "/winget-pkgs\n"},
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

func (f *wingetFake) release(t *testing.T, names ...string) {
	t.Helper()

	sums := make([]string, 0, len(names))

	for _, name := range names {
		sum := sha256.Sum256([]byte("zip"))
		sums = append(sums, hex.EncodeToString(sum[:])+"  "+name+"\n")
		f.assets[name] = []byte("zip")
	}

	sig, err := release.Sign(f.signer, tag, []byte(strings.Join(sums, "")))
	if err != nil {
		t.Fatal(err)
	}

	f.assets["checksums.txt"], f.assets["checksums.txt.sig"] = []byte(strings.Join(sums, "")), sig
}

func releasedZip(t *testing.T) (*wingetFake, []hybrid.PublicKey) {
	t.Helper()

	_, signer, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	fake := &wingetFake{
		assets: map[string][]byte{},
		signer: signer,
		state: `{"isDraft":false,"isPrerelease":false,"publishedAt":"2026-12-30T13:43:47Z",` +
			`"body":"` + "`rtly`" + ` [does](https://rattlery.dev) more. rtly is the package manager for Rattle.` +
			`\n\n**New**\n\n- hidden"}`,
		versions: "0.9.0\n1.0.0\n",
		open:     "",
		account:  publisher,
		verified: "true\n",
		viewed:   "",
		own:      "",
		calls:    nil,
	}
	fake.release(t, windows)

	return fake, []hybrid.PublicKey{signer.Public()}
}

func tooling(fake *wingetFake, out *bytes.Buffer) *wingetTools {
	validated := func(context.Context, string) (bool, error) { return true, nil }

	return &wingetTools{fake.run, validated, func(time.Duration) {}, out, address, false}
}

func offering(
	t *testing.T, fake *wingetFake, keys []hybrid.PublicKey, extra ...string,
) (string, error) {
	t.Helper()

	var out bytes.Buffer

	err := winget(t.Context(), append([]string{tag}, extra...), tooling(fake, &out), keys)

	return out.String(), err
}

func opensPull(call string) bool { return strings.HasPrefix(call, "pr create") }

func writes(call string) bool {
	return opensPull(call) || strings.Contains(call, "--method") ||
		strings.Contains(call, "graphql") ||
		strings.Contains(call, "/git/refs")
}

func holds(text string, parts ...string) bool {
	return !slices.ContainsFunc(
		parts,
		func(part string) bool { return !strings.Contains(text, part) },
	)
}

func readBack(t *testing.T, folder, name string) string {
	t.Helper()

	got, err := fs.ReadFile(os.DirFS(folder), name)
	if err != nil {
		t.Fatal(err)
	}

	return string(got)
}

func TestWingetDryRunWritesTheNewManifestAndPushesNothing(t *testing.T) {
	t.Parallel()

	fake, keys := releasedZip(t)
	folder := t.TempDir()

	out, err := offering(t, fake, keys, "--dry-run", folder)
	if err != nil || slices.ContainsFunc(fake.calls, writes) || !holds(out, folder, "body.md") {
		t.Fatalf("%v %q %s", err, fake.calls, out)
	}

	sum := sha256.Sum256([]byte("zip"))
	want := strings.NewReplacer(
		"1.0.0", "1.2.3", "2026-12-24", "2026-12-30",
		"9BF26BE0243B10070F1A1334AB9D5017D50D734E844B48721112C7A6DF81392B",
		strings.ToUpper(hex.EncodeToString(sum[:])),
	).Replace(oldManifest)
	installerFile := readBack(t, folder, manifests+"/1.2.3/Rattlery.rtly.installer.yaml")

	if installerFile != want {
		t.Fatal(installerFile)
	}

	body := readBack(t, folder, "body.md")
	if !holds(
		body,
		"I am the publisher of rtly. This updates Rattlery.rtly from 1.0.0 to 1.2.3.",
		"Also changed: Description, Tags, Documentations, InstallationNotes, ReleaseNotes.",
		"- [x] Signed",
		"- [ ] Linked",
		"- [x] Checked",
		"- [x] This PR",
		"- [x] Validated",
		"- [ ] Tested",
		"- [x] Manifest conforms",
	) || holds(body, "<!--") || holds(body, "Issue Number") {
		t.Fatal(body)
	}
}

func TestWingetWritesTheListing(t *testing.T) {
	t.Parallel()

	fake, keys := releasedZip(t)
	folder := t.TempDir()

	_, err := offering(t, fake, keys, "--dry-run", folder)
	if err != nil {
		t.Fatal(err)
	}

	locale := readBack(t, folder, manifests+"/1.2.3/Rattlery.rtly.locale.en-US.yaml")
	if !holds(
		locale,
		"Description: |-\n  Find, add",
		"- transparency-log\n",
		"/docs\n",
		"InstallationNotes: Open",
		"ReleaseNotes: |-\n  rtly does more.\nManifestType:",
	) ||
		holds(locale, "one line") {
		t.Fatal(locale)
	}

	for line := range strings.SplitSeq(listing, "\n") {
		if len(line) >= notesWidth {
			t.Error(line)
		}
	}
}

func TestWingetAddsTheArmInstaller(t *testing.T) {
	t.Parallel()

	fake, keys := releasedZip(t)
	fake.release(t, windows, arm64)
	folder := t.TempDir()

	_, err := offering(t, fake, keys, "--dry-run", folder)
	if err != nil {
		t.Fatal(err)
	}

	got := readBack(t, folder, manifests+"/1.2.3/Rattlery.rtly.installer.yaml")
	body := readBack(t, folder, "body.md")

	if !holds(got, "- Architecture: x64\n", "- Architecture: arm64\n", "/v1.2.3/"+arm64) ||
		!holds(body, "Also changed: Installers, ") {
		t.Fatal(got, body)
	}
}

func TestWingetSubmitsForTheTokensAccount(t *testing.T) {
	t.Parallel()

	for account, opening := range map[string]string{
		publisher:  "I am the publisher of rtly. This updates",
		"rtly-bot": "This is an automated update from the publisher of rtly. It updates",
	} {
		fake, keys := releasedZip(t)
		fake.account = account
		fake.open = "6 theirs Update: Rattlery.rtly to 1.1.0\n"

		out, err := offering(t, fake, keys, "--submit")
		calls := strings.Join(fake.calls, "\n")

		if err != nil ||
			!holds(
				calls,
				"repos/"+account+"/winget-pkgs/git/refs -f ref=refs/heads/rattlery.rtly-1.2.3",
				"input[branch][repositoryNameWithOwner]="+account+"/winget-pkgs",
				"--head "+account+":rattlery.rtly-1.2.3",
			) ||
			!holds(out, opening, "- [x] Tested", "nobody can answer it there: "+address,
				"left as it is: #6\n",
				"Pull request: https://github.com/microsoft/winget-pkgs/pull/7\n") ||
			strings.Count(out, " (in the run above)\n") != 2 {
			t.Error(account, err, calls, out)
		}
	}
}

func TestWingetOpensNoPullRequestForAnUnverifiedCommit(t *testing.T) {
	t.Parallel()

	fake, keys := releasedZip(t)
	fake.verified = "false\n"

	_, err := offering(t, fake, keys, "--submit")
	if !errors.Is(err, errUnverified) || slices.ContainsFunc(fake.calls, opensPull) {
		t.Fatalf("%v %q", err, fake.calls)
	}
}

func TestWingetSubmitsOnlyFromARun(t *testing.T) {
	t.Parallel()

	fake, keys := releasedZip(t)
	tools := tooling(fake, &bytes.Buffer{})
	tools.passed = ""

	err := winget(t.Context(), []string{tag, "--submit"}, tools, keys)
	if !errors.Is(err, errNoRun) || len(fake.calls) != 0 {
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
		"an open pull":       {func(f *wingetFake) { f.open = "8 theirs Update: Rattlery.rtly to 1.2.3\n" }, errOpen},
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

func TestWatchEndsByWhatBecameOfThePullRequest(t *testing.T) {
	t.Parallel()

	for name, item := range map[string]struct {
		want         error
		viewed, says string
	}{
		"merged": {nil, `{"state":"MERGED","labels":[]}`, "Merged: "},
		"closed": {errClosed, `{"state":"CLOSED","labels":[]}`, ""},
		"failed": {errFailed, `{"state":"OPEN","labels":[{"name":"Validation-Executable-Error"}]}`, ""},
		"open": {
			nil, `{"state":"OPEN","labels":[{"name":"Something-New"}]}`,
			"with the labels: Something-New\nLook again with: gh pr view url",
		},
		"unread": {errUnseen, "", ""},
	} {
		var out bytes.Buffer

		fake, _ := releasedZip(t)
		fake.viewed = item.viewed

		err := watch(t.Context(), "url", tooling(fake, &out))
		if !errors.Is(err, item.want) || !holds(out.String(), "Pull request: url", item.says) {
			t.Error(name, err, out.String())
		}
	}
}

func TestOnlyRefusingLabelsEndTheWatchRed(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		"Validation-Unattended-Failed", "Validation-Hash-Verification-Failed", "PUA-Detection", "Needs-CLA",
		"Needs-Author-Feedback", "Changes-Requested", "Binary-Validation-Error", "URL-Validation-Error",
		"Manifest-Validation-Error", "Error-Hash-Mismatch",
	} {
		if !refuses(name, []string{name}) || refuses(name, []string{name, "Waived-" + name}) {
			t.Error(name)
		}
	}

	for _, name := range []string{
		"Internal-Error", "Internal-Error-Dynamic-Scan", "Waived-Validation-Executable-Error",
		"Azure-Pipeline-Passed", "Needs-Manual-Review", "Something-New",
	} {
		if refuses(name, []string{name}) {
			t.Error(name)
		}
	}
}

func TestWingetLeavesItsOwnOpenPullRequest(t *testing.T) {
	t.Parallel()

	fake, keys := releasedZip(t)
	fake.own = "https://example.com/pull/9\n"
	fake.open = "9 " + branchOf("1.2.3") + " Update: Rattlery.rtly to 1.2.3\n"

	out, err := offering(t, fake, keys, "--submit")
	asked := "repos/" + community + "/pulls?state=open&head=" + publisher + ":rattlery.rtly-1.2.3"

	if err != nil || slices.ContainsFunc(fake.calls, writes) ||
		!holds(strings.Join(fake.calls, "\n"), asked) ||
		!holds(out, "Pull request: https://example.com/pull/9\n") {
		t.Fatal(err, fake.calls, out)
	}

	_, err = offering(t, fake, keys, "--dry-run", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
}

func TestWingetNeverPrintsAStrangersTitle(t *testing.T) {
	t.Parallel()

	fake, keys := releasedZip(t)
	fake.open = "8 theirs Rattlery.rtly 1.2.3 rude words\n"

	_, err := offering(t, fake, keys, "--submit")
	if !errors.Is(err, errOpen) || !holds(err.Error(), "#8") || holds(err.Error(), "rude") {
		t.Fatal(err)
	}
}

func TestReleaseNotesAreTheShortLead(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("A sentence of some words. ", 40)
	got := releaseNotes(long + "\n\n## Fixed\n\nlater")

	if len(got) > notesMost+100 || !holds(got, "words.\n") || holds(got, "later") {
		t.Fatal(got)
	}

	if got = releaseNotes("**Fixed**\n\n- one"); got != "" {
		t.Fatal(got)
	}

	old := "PackageVersion: 1.0.0\nReleaseNotes: |-\n  old\nManifestType: defaultLocale\n"
	next := new(offer)
	next.version, next.previous = "1.2.3", "1.0.0"

	text := listed(old, "")

	if holds(text, "old") || !slices.Contains(differing(old, text, next), "ReleaseNotes") {
		t.Fatal(text)
	}
}

func TestBodyDoesNotClaimAnUntestedArmInstall(t *testing.T) {
	t.Parallel()

	next := new(offer)
	next.installers, next.armless = make([]installer, 2), true

	if got := runners(next); !holds(got, "arm64 could not be installed") {
		t.Fatal(got)
	}
}

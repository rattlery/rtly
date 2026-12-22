package main

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	libName       = "acme/lib"
	ver100        = "1.0.0"
	ver110        = "1.1.0"
	provedClaims  = `{"properties":[{"name":"safe","status":"proved","says":"no overflow"}],"holes":0}`
	assumedClaims = `{"properties":[{"name":"safe","status":"assumed","says":"no overflow"}],"holes":0}`
)

func updateFixture(
	t *testing.T,
	fresh time.Duration,
	newClaims string,
) (*fetch.Client, *bytes.Buffer, lock.Package) {
	t.Helper()

	t.Chdir(t.TempDir())

	now := time.Now()
	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {
			Time:   now.Add(-400 * time.Hour),
			Claims: provedClaims,
			Data:   fetchtest.TarWith(t, "module a\n"),
		},
		ver110: {
			Time:   now.Add(-fresh),
			Claims: newClaims,
			Data:   fetchtest.TarWith(t, "module b\n"),
		},
	})

	client := hub.Client()

	res, err := client.Add(context.Background(), ".", "acme/lib@1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	return client, new(bytes.Buffer), res.Package
}

func TestUpdateWarnsWhenAContractGetsWeaker(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, out, pkg := updateFixture(t, 200*time.Hour, assumedClaims)
	client.Cooldown = 72 * time.Hour

	changed, err := updateOne(
		context.Background(),
		env{
			stdin:      nil,
			stdout:     out,
			errlog:     nil,
			client:     nil,
			canPublish: false,
			progress:   nil,
			reply:      nil,
		},
		client,
		&pkg,
		applyUpdate,
	)
	if err != nil || !changed {
		t.Fatalf("%v %v", changed, err)
	}

	for _, want := range []string{
		"Updated acme/lib 1.0.0 to 1.1.0",
		"Warning: acme/lib 1.1.0 weakens a contract (1 changes)",
		"rtly diff acme/lib 1.0.0 1.1.0",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %q", want, out.String())
		}
	}

	file, err := lock.Read(".")
	if err != nil || file.Packages[0].Version != ver110 {
		t.Fatalf("%+v %v", file, err)
	}
}

func TestUpdateStaysQuietWhenNothingIsWeaker(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, out, pkg := updateFixture(t, 200*time.Hour, provedClaims)

	changed, err := updateOne(
		context.Background(),
		env{
			stdin:      nil,
			stdout:     out,
			errlog:     nil,
			client:     nil,
			canPublish: false,
			progress:   nil,
			reply:      nil,
		},
		client,
		&pkg,
		applyUpdate,
	)
	if err != nil || !changed || strings.Contains(out.String(), "Warning") {
		t.Fatalf("%v %v %q", changed, err, out.String())
	}
}

func TestUpdateHoldsBackAFreshVersion(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, out, pkg := updateFixture(t, 2*time.Hour, assumedClaims)
	client.Cooldown = 72 * time.Hour

	changed, err := updateOne(
		context.Background(),
		env{
			stdin:      nil,
			stdout:     out,
			errlog:     nil,
			client:     nil,
			canPublish: false,
			progress:   nil,
			reply:      nil,
		},
		client,
		&pkg,
		applyUpdate,
	)
	if err != nil || changed ||
		!strings.Contains(out.String(), "Note: acme/lib 1.1.0 was published 2 hours ago") {
		t.Fatalf("%v %v %q", changed, err, out.String())
	}

	file, err := lock.Read(".")
	if err != nil || file.Packages[0].Version != ver100 {
		t.Fatalf("%+v %v", file, err)
	}
}

func TestParseCooldown(t *testing.T) {
	t.Parallel()

	for _, scenario := range []struct {
		args  []string
		rest  []string
		hours int
	}{
		{[]string{libName, flagCooldown, "12"}, []string{libName}, 12},
		{[]string{flagCooldown + "=0", libName}, []string{libName}, 0},
		{[]string{libName}, []string{libName}, noOverride},
	} {
		opts, err := parseCooldown(cmdAdd, scenario.args)
		if err != nil || opts.hours != scenario.hours || !slices.Equal(opts.rest, scenario.rest) {
			t.Errorf("%v: %+v %v", scenario.args, opts, err)
		}
	}
}

func TestParseCooldownNow(t *testing.T) {
	t.Parallel()

	opts, err := parseCooldown(cmdAdd, []string{libName, flagNow})
	if err != nil || opts.hours != 0 || len(opts.rest) != 1 {
		t.Fatalf("%+v %v", opts, err)
	}
}

func TestParseCooldownRejectsBadFlags(t *testing.T) {
	t.Parallel()

	for _, bad := range [][]string{
		{flagCooldown}, {flagCooldown, "x"}, {flagCooldown + "=-3"}, {"--soon"},
	} {
		_, err := parseCooldown(cmdAdd, bad)
		if err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestDiffAndUpdateUsage(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, args := range [][]string{
		{cmdDiff, libName, ver100},
		{cmdDiff, "acme/lib@1.0.0", ver100, ver110},
		{cmdDiff, libName, "1.0", ver110},
		{cmdUpdate, "acme/lib@1.0.0"},
		{cmdUpdate, libName},
		{cmdAdd, "--cooldown", "5"},
	} {
		code, _, errText := runCLI(t, args...)
		if code != exitUsage || errText == "" {
			t.Errorf("%v: code %d, err %q", args, code, errText)
		}
	}

	err := os.WriteFile(lock.FileName, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	code, out, _ := runCLI(t, cmdUpdate)
	if code != exitOK || !strings.Contains(out, "nothing to update") {
		t.Errorf("code %d, out %q", code, out)
	}
}

func TestDiffAndUpdateHelp(t *testing.T) {
	t.Parallel()

	code, out, _ := runCLI(t, cmdDiff, "--help")
	if code != exitOK || !strings.Contains(out, "Usage: rtly diff <owner/name> <old> <new>") {
		t.Fatalf("%d %q", code, out)
	}

	code, out, _ = runCLI(t, cmdUpdate, "-h")
	if code != exitOK || !strings.Contains(out, "cooldown_hours in rtly.toml") {
		t.Fatalf("%d %q", code, out)
	}
}

func TestUpdateSaysWhatIsHeldBackAndSucceeds(t *testing.T) {
	t.Chdir(t.TempDir())

	now := time.Now()
	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {
			Time:   now.Add(-10 * time.Hour),
			Claims: provedClaims,
			Data:   fetchtest.TarWith(t, "module a\n"),
		},
		ver110: {
			Time:   now.Add(-5 * time.Hour),
			Claims: provedClaims,
			Data:   fetchtest.TarWith(t, "module b\n"),
		},
	})

	client := hub.Client()

	res, err := client.Add(context.Background(), ".", "acme/lib@1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	client.Cooldown = 72 * time.Hour
	out := new(bytes.Buffer)

	err = updateAll(
		context.Background(),
		env{
			stdin:      nil,
			stdout:     out,
			errlog:     nil,
			client:     nil,
			canPublish: false,
			progress:   nil,
			reply:      nil,
		},
		client,
		[]lock.Package{res.Package},
		applyUpdate,
	)
	if err != nil ||
		!strings.Contains(
			out.String(),
			"acme/lib 1.1.0 is held back by the 72 hour cooldown until ",
		) ||
		strings.Contains(out.String(), "Up to date") {
		t.Fatalf("%v %q", err, out.String())
	}
}

func TestUnknownFlagPrintsTheCommandUsage(t *testing.T) {
	t.Parallel()

	for _, name := range []string{cmdAdd, cmdUpdate} {
		_, err := parseCooldown(name, []string{"--bogus"})

		entry, _ := docFor(name)
		if err == nil || !strings.Contains(err.Error(), "Usage: "+entry.usageLine()) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

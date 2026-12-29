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
	libName       = "github.com/acme/lib"
	ver100        = "1.0.0"
	ver102        = "1.0.2"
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

	res, err := client.Add(context.Background(), ".", "github.com/acme/lib@1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	return client, new(bytes.Buffer), res.Package
}

func TestUpdateWarnsWhenAContractGetsWeaker(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, out, pkg := updateFixture(t, 200*time.Hour, assumedClaims)

	changed, err := updateOne(
		context.Background(),
		env{
			stdin:      nil,
			stdout:     out,
			errlog:     nil,
			client:     nil,
			canPublish: false,
			progress:   nil,
		},
		client,
		&pkg,
		applyUpdate,
	)
	if err != nil || !changed {
		t.Fatalf("%v %v", changed, err)
	}

	for _, want := range []string{
		"Updated github.com/acme/lib 1.0.0 to 1.1.0",
		"Warning: github.com/acme/lib 1.1.0 weakens a contract (1 change)",
		"rtly diff github.com/acme/lib 1.0.0 1.1.0",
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
		},
		client,
		&pkg,
		applyUpdate,
	)
	if err != nil || !changed || strings.Contains(out.String(), "Warning") {
		t.Fatalf("%v %v %q", changed, err, out.String())
	}
}

func TestUpdateTakesAFreshVersion(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, out, pkg := updateFixture(t, 0, provedClaims)

	err := updateAll(
		context.Background(),
		env{
			stdin:      nil,
			stdout:     out,
			errlog:     nil,
			client:     nil,
			canPublish: false,
			progress:   nil,
		},
		client,
		[]lock.Package{pkg},
		applyUpdate,
	)

	file, readErr := lock.Read(".")
	if err != nil || readErr != nil || file.Packages[0].Version != ver110 {
		t.Fatalf("%v %v %q", err, readErr, out.String())
	}
}

func TestOldWaitFlagsAreDropped(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{
		{libName, flagCooldown, "12"},
		{flagCooldown + "=0", libName},
		{flagNow, libName},
	} {
		rest, err := dropWaitFlags(cmdAdd, args)
		if err != nil || !slices.Equal(rest, []string{libName}) {
			t.Errorf("%v: %v %v", args, rest, err)
		}
	}
}

func TestDiffAndUpdateUsage(t *testing.T) {
	t.Chdir(t.TempDir())

	for _, args := range [][]string{
		{cmdDiff, libName, ver100},
		{cmdDiff, lib100, ver100, ver110},
		{cmdDiff, libName, "1.0", ver110},
		{cmdUpdate, "github.com/acme/lib@1.0.0"},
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

	if code, _, errText := runCLI(t, cmdUpdate, libName); code != exitRefused {
		t.Errorf("code %d, err %q", code, errText)
	}

	code, out, _ := runCLI(t, cmdUpdate)
	if code != exitOK || !strings.Contains(out, "nothing to update") {
		t.Errorf("code %d, out %q", code, out)
	}
}

func TestDiffAndUpdateHelp(t *testing.T) {
	t.Parallel()

	code, out, _ := runCLI(t, cmdHelp, cmdDiff)
	if code != exitOK ||
		!strings.Contains(out, "Usage: rtly diff <github.com/owner/name> <old> <new>") {
		t.Fatalf("%d %q", code, out)
	}

	code, out, _ = runCLI(t, cmdUpdate, "-h")
	if code != exitOK || !strings.Contains(out, "--dry-run") {
		t.Fatalf("%d %q", code, out)
	}
}

func TestUnknownFlagPrintsTheCommandUsage(t *testing.T) {
	t.Parallel()

	for _, name := range []string{cmdAdd, cmdUpdate} {
		_, err := dropWaitFlags(name, []string{"--bogus"})

		entry, _ := docFor(name)
		if err == nil || !strings.Contains(err.Error(), "Usage: "+entry.usageLine()) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

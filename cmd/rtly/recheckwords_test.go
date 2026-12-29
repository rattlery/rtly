package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/fetch"
)

type built struct {
	err               error
	out, warns, ticks string
}

func buildWith(ctx context.Context, t *testing.T, mode string, free uint64) built {
	t.Helper()
	t.Chdir(t.TempDir())

	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(fakeFile, []byte(mode), ownerFile)
	if err != nil {
		t.Fatal(err)
	}

	var out, warns, ticks bytes.Buffer

	runner := &bazelRunner{
		path: self, rattle: t.TempDir(), cache: t.TempDir(),
		opts: claims.Options{StatedNames: false, RepoRules: false, Sources: nil},
		out:  &out, warn: log.New(&warns, "", 0), ticks: &ticks,
		free:   func(string) (uint64, bool) { return free, true },
		memory: nil, tick: 10 * time.Millisecond, limit: 0,
	}

	plan := new(claims.Plan)
	plan.Library = path.Base(libName)

	libs, err := runner.build(ctx, ".", []claims.Plan{*plan})
	if err == nil {
		err = libs[0].why
	}

	return built{out: out.String(), warns: warns.String(), ticks: ticks.String(), err: err}
}

func TestRecheckSaysWhatTheBuildTakesAndCountsUp(t *testing.T) { //nolint:paralleltest // t.Chdir
	got := buildWith(context.Background(), t, "slow", buildNeeds)
	if got.err != nil || got.warns != "" || !strings.Contains(got.out, "about 10 minutes") ||
		!strings.Contains(got.out, "10 GB of memory") || !strings.Contains(got.ticks, "so far") ||
		!strings.HasSuffix(got.ticks, "\r\x1b[2K") {
		t.Fatalf("%+v", got)
	}

	quiet := context.WithValue(context.Background(), quietKey{}, true)

	got = buildWith(quiet, t, "", buildNeeds)
	if got.err != nil || got.out != "" {
		t.Fatalf("%+v", got)
	}
}

func TestRecheckWarnsOfLittleSpace(t *testing.T) { //nolint:paralleltest // t.Chdir
	got := buildWith(context.Background(), t, "", buildNeeds-1)
	if got.err != nil || !strings.HasPrefix(got.warns, "Warning: "+os.TempDir()) ||
		!strings.Contains(got.warns, "TMPDIR") {
		t.Fatalf("%+v", got)
	}

	if free, known := freeBytes(os.TempDir()); !known || free == 0 {
		t.Fatal("no free space read for the temporary folder")
	}
}

func TestRecheckSaysWhenTheDiskRanOut(t *testing.T) { //nolint:paralleltest // t.Chdir
	got := buildWith(context.Background(), t, "crash", buildNeeds)
	if !errors.Is(got.err, errBazelFailed) || got.warns != "" {
		t.Fatalf("%+v", got)
	}

	got = buildWith(context.Background(), t, "crash", 0)
	full := "The disk was full: " + os.TempDir()

	if !errors.Is(got.err, errBazelFailed) || !strings.Contains(got.warns, full) {
		t.Fatalf("%+v", got)
	}
}

func TestRecheckStoppedSaysSo(t *testing.T) {
	hub := recheckHub(t)
	t.Chdir(t.TempDir())

	spec, err := fetch.ParseSpec(libName + "@" + ver100)
	if err != nil {
		t.Fatal(err)
	}

	pick := picked(fakeRunner{err: errStopped, statuses: nil}, localHash)
	err = runRecheck(context.Background(), &bytes.Buffer{}, hub.Client(), pick, spec)

	if !errors.Is(err, errStopped) || err.Error() != errStopped.Error() ||
		finish(cmdRecheck, err, exitRefused) != exitCannotRun {
		t.Fatal(err)
	}
}

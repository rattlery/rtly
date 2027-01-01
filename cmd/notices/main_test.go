package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

const builtSum = "h1:built"

//nolint:exhaustruct_v5 // only what the notices read
func built(string) (*debug.BuildInfo, error) {
	return &debug.BuildInfo{
		GoVersion: "go1.27.5",
		Main:      debug.Module{Path: "example.com/rtly", Version: "(devel)"},
		Deps:      []*debug.Module{{Path: "example.com/dep", Version: "v1.0.0", Sum: builtSum}},
	}, nil
}

// A module whose top folder and part folder both hold the licence.
func module(t *testing.T, licence string) string {
	t.Helper()

	dir := t.TempDir()

	err := os.MkdirAll(filepath.Join(dir, "part"), 0o750)
	if err != nil {
		t.Fatal(err)
	}

	if licence == "" {
		return dir
	}

	for _, name := range []string{"LICENSE", filepath.Join("part", "LICENSE")} {
		file := filepath.Join(dir, name)

		err = os.WriteFile(file, []byte(licence), 0o600) //nolint:gosec // test folder
		if err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

func collect(t *testing.T, licence, sum string) (string, error) {
	t.Helper()

	own, err := os.ReadFile(filepath.Join("..", "..", "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}

	dep := module(t, licence)
	job := collector{
		info: built,
		root: module(t, string(own)),
		download: func(_ context.Context, name string) ([]byte, error) {
			dir := dep
			if strings.HasPrefix(name, "golang.org/toolchain@") {
				dir = module(t, string(own))
			}

			return json.Marshal(map[string]string{"Dir": dir, "Sum": sum})
		},
	}

	return job.notices(t.Context(), "rtly")
}

func TestNoticesCoverEveryModule(t *testing.T) {
	t.Parallel()

	own, err := os.ReadFile(filepath.Join("..", "..", "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := collect(t, string(own), builtSum)
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"example.com/rtly: LICENSE", "golang.org/toolchain v0.0.1-go1.27.5.linux-amd64: LICENSE",
		"example.com/dep v1.0.0: LICENSE", "example.com/dep v1.0.0: part/LICENSE",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q", want)
		}
	}

	if strings.Contains(got, "example.com/rtly: part/LICENSE") {
		t.Error("took a folder of our own tree")
	}
}

func TestNoticesStop(t *testing.T) {
	t.Parallel()

	for name, spoil := range map[string]struct{ licence, sum string }{
		"no licence":                  {licence: "", sum: builtSum},
		"an unknown licence":          {licence: "All rights reserved.", sum: builtSum},
		"other source than was built": {licence: "All rights reserved.", sum: "h1:other"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := collect(t, spoil.licence, spoil.sum)
			if !errors.Is(err, errRefused) {
				t.Fatal(err)
			}
		})
	}
}

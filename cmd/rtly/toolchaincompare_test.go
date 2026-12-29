package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

// compareBuild puts a build holding these two files in RATTLE_HOME.
func compareBuild(t *testing.T, rattle, antt string) {
	t.Helper()

	home := t.TempDir()
	suffix := ""

	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}

	for path, body := range map[string]string{
		filepath.Join(home, "rattle", "build", "rattle"+suffix):                     rattle,
		filepath.Join(home, "rattle", "build", "cargo", "release", anttTool+suffix): antt,
	} {
		put(t, path, body)

		err := os.Chmod(path, 0o700) //nolint:gosec // a program
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("RATTLE_HOME", home)
}

func compared(t *testing.T, got *fresh) (string, error) {
	t.Helper()
	got.out.Reset()

	err := toolchainCmd(got.ctx(), got.deps, []string{wordCompare})

	return got.out.String(), err
}

func TestCompareSaysSameOrDifferentAndInstallsNothing(t *testing.T) { //nolint:paralleltest // Chdir
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")

	compareBuild(t, "rattle", "other")

	out, err := compared(t, got)
	if err != nil || !strings.Contains(out, "rattle: same") ||
		!strings.Contains(out, "antt: different") ||
		!strings.Contains(out, "Different is not an error") ||
		!strings.Contains(got.errs.String(), "rtly cache clean removes it") {
		t.Fatal(err, out, got.errs)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}

	_, err = os.Stat(filepath.Join(home, ".rattle", "toolchains"))
	if !errors.Is(err, os.ErrNotExist) || served.ArchiveHits.Load() != 1 {
		t.Fatal(err, served.ArchiveHits.Load())
	}
}

func TestCompareReadsTheInstalledCopyWithoutDownloading(t *testing.T) {
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")

	err := toolchainCmd(got.ctx(), got.deps, []string{wordInstall})
	if err != nil {
		t.Fatal(err, got.errs)
	}

	compareBuild(t, "rattle", anttTool)
	t.Setenv("RTLY_LOCAL_COMPILER", "1")

	out, err := compared(t, got)
	if err != nil || !strings.Contains(out, "rattle: same") ||
		!strings.Contains(out, "antt: same") ||
		strings.Contains(out, "Different") || served.ArchiveHits.Load() != 1 {
		t.Fatal(err, out, served.ArchiveHits.Load())
	}
}

func TestCompareDownloadsNothingWhenItMustNot(t *testing.T) {
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")

	_, err := compared(t, got)
	if !errors.Is(err, claims.ErrNoOwn) {
		t.Fatal(err)
	}

	compareBuild(t, "rattle", anttTool)
	t.Setenv("RTLY_LOCAL_COMPILER", "1")

	want := "run RTLY_LOCAL_COMPILER=0 rtly toolchain compare"
	if runtime.GOOS == "windows" {
		want = "run $env:RTLY_LOCAL_COMPILER=0; rtly toolchain compare"
	}

	_, err = compared(t, got)
	if err == nil || !strings.Contains(err.Error(), "download none") ||
		!strings.Contains(err.Error(), want) ||
		served.ArchiveHits.Load() != 0 {
		t.Fatal(err, served.ArchiveHits.Load())
	}
}

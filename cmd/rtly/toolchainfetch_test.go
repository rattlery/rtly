package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/pack"
)

const downloadLine = "Downloading the Rattle toolchain ("

func compilerHub(t *testing.T) *fetchtest.Hub {
	t.Helper()

	sum := func(text string) string {
		digest := sha256.Sum256([]byte(text))

		return "sha256:" + hex.EncodeToString(digest[:])
	}
	files := fstest.MapFS{}

	for name, body := range map[string]string{
		"toolchain.json": `{"platform":"x86_64-linux","rattle":"` + sum("rattle") +
			`","antt":"` + sum("antt") + `"}`,
		"bin/rattle":              "rattle",
		"bin/" + anttTool:         anttTool,
		"src/rattle/MODULE.bazel": "module",
		pack.ManifestFile:         "{}",
	} {
		files[name] = &fstest.MapFile{
			Data:    []byte(body),
			Mode:    0o755,
			ModTime: time.Time{},
			Sys:     nil,
		}
	}

	var data bytes.Buffer

	err := archive.Write(&data, files)
	if err != nil {
		t.Fatal(err)
	}

	return fetchtest.New(t, "rattlery", "rattle-toolchain", map[string][]byte{ver100: data.Bytes()})
}

type fresh struct {
	out, errs *bytes.Buffer
	host      machine
	deps      env
}

func freshMachine(t *testing.T, served *fetchtest.Hub, flags string) *fresh {
	t.Helper()
	runHub(t, served)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", "")
	t.Setenv("RATTLE_HOME", "")
	t.Setenv(agent.DownloadCompilerEnv, "")

	// A yes another test kept would make this new install a toolchain.
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("AppData", config)

	mustRun(t, cmdNew, "github.com/acme/widgets", "--no-agents")

	// The tests of the yes itself take it back.
	t.Setenv(agent.DownloadCompilerEnv, "1")
	t.Chdir("widgets")
	buildPrograms(t)

	cpu := filepath.Join(t.TempDir(), "cpuinfo")
	put(t, cpu, "flags : "+flags+"\n")

	var out, errs bytes.Buffer

	return &fresh{
		out: &out, errs: &errs,
		host: machine{goos: goosLinux, goarch: goarchAMD64, cpuinfo: cpu, meminfo: ""},
		deps: env{
			stdin:      strings.NewReader(""),
			stdout:     &out,
			errlog:     log.New(&errs, "", 0),
			progress:   io.Discard,
			client:     &hub.Client{Base: served.Server.URL, HTTP: http.DefaultClient},
			canPublish: true,
		},
	}
}

func (machine *fresh) ctx() context.Context {
	return context.WithValue(context.Background(), machineKey{}, machine.host)
}

// buildPrograms puts a bazel and a gcc that cannot run on PATH.
func buildPrograms(t *testing.T) string {
	t.Helper()

	bin := t.TempDir()

	for _, name := range []string{"bazel", "bazel.exe", "gcc", "gcc.exe"} {
		put(t, filepath.Join(bin, name), "x")

		err := os.Chmod(filepath.Join(bin, name), 0o700) //nolint:gosec // a program
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("PATH", bin)

	return bin
}

func publishOnce(t *testing.T, got *fresh) string {
	t.Helper()

	err := publishCmd(got.ctx(), got.deps, []string{flagYes})
	if err == nil {
		t.Fatal("publish went through without a real bazel")
	}

	return err.Error()
}

func TestPublishFetchesAMissingToolchainOnce(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")

	problem := publishOnce(t, got)
	if strings.Count(got.out.String(), downloadLine) != 1 || served.ArchiveHits.Load() != 1 ||
		strings.Contains(problem, "toolchain") || strings.Contains(got.out.String(), "PATH") ||
		strings.Contains(got.out.String(), "local_path_override") {
		t.Fatal(served.ArchiveHits.Load(), got.out, got.errs, problem)
	}

	got.out.Reset()
	publishOnce(t, got)

	if strings.Contains(got.out.String(), downloadLine) || served.ArchiveHits.Load() != 1 {
		t.Fatal(served.ArchiveHits.Load(), got.out, got.errs)
	}
}

func TestClaimsJSONSaysTheDownloadOnStderr(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")

	err := claimsCmd(got.ctx(), got.deps, []string{flagJSON})
	if err == nil || got.out.Len() != 0 || !strings.Contains(got.errs.String(), downloadLine) {
		t.Fatal(err, got.out, got.errs)
	}
}

func TestClaimsFetchesTheToolchainForBareSource(t *testing.T) {
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")

	t.Chdir(t.TempDir())
	put(t, "lib.rt", "x")

	err := claimsCmd(got.ctx(), got.deps, nil)
	if err != nil || served.ArchiveHits.Load() != 1 {
		t.Fatal(err, served.ArchiveHits.Load(), got.out, got.errs)
	}
}

func TestAProjectWithItsOwnRattleDownloadsNothing(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := compilerHub(t)
	got := freshMachine(t, served, "avx2")

	own, err := filepath.Abs("../own")
	if err != nil {
		t.Fatal(err)
	}

	put(t, "../own/build/rattle", "rattle")

	module, err := os.OpenFile("MODULE.bazel", os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = module.WriteString(
		"local_path_override(module_name = \"rattle\", path = \"" + filepath.ToSlash(own) + "\")\n")

	err = errors.Join(err, module.Close())
	if err != nil {
		t.Fatal(err)
	}

	publishOnce(t, got)

	if served.ArchiveHits.Load() != 0 || strings.Contains(got.out.String(), downloadLine) {
		t.Fatal(served.ArchiveHits.Load(), got.out, got.errs)
	}
}

// noToolchainSaid ends both the plain message and the one for a line of rtly's own.
const noToolchainSaid = "no toolchain is installed: "

func TestNoToolchainIsFetchedWithoutAVX2(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := compilerHub(t)
	got := freshMachine(t, served, "sse4_2")

	problem := publishOnce(t, got)
	if served.ArchiveHits.Load() != 0 || got.errs.Len() != 0 ||
		!strings.Contains(problem, noToolchainSaid) {
		t.Fatal(served.ArchiveHits.Load(), got.out, got.errs, problem)
	}
}

func TestAFailedToolchainDownloadKeepsTheAdvice(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := fetchtest.New(t, "acme", "lib", map[string][]byte{ver100: fetchtest.Tar(t)})
	got := freshMachine(t, served, "avx2")

	problem := publishOnce(t, got)
	if !strings.Contains(got.errs.String(), "could not get the Rattle toolchain") ||
		!strings.Contains(problem, noToolchainSaid) {
		t.Fatal(got.out, got.errs, problem)
	}
}

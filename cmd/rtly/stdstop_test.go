package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/projlock"
	"github.com/rattlery/rtly/internal/toolchain"
)

func halfStd(t *testing.T, project stdProject, then func(r *http.Request)) {
	t.Helper()

	inner, body := project.served.Server.Config.Handler, packedProof(t)
	project.served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if !strings.HasPrefix(req.URL.Path, "/std/") {
				inner.ServeHTTP(resp, req)

				return
			}

			resp.Header().Set("Content-Length", strconv.Itoa(len(body)))
			_, _ = resp.Write(body[:len(body)/2]) //nolint:errcheck // a test

			err := http.NewResponseController(resp).Flush()
			if err != nil {
				t.Error(err)
			}

			then(req)
		})
}

func TestACutStdDownloadExitsAsANetworkError(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)
	halfStd(t, project, func(*http.Request) { panic(http.ErrAbortHandler) })

	err := project.std(t)
	if code := finish(cmdToolchain, err, exitRefused); code != exitNetwork {
		t.Errorf("exit %d: %v", code, err)
	}
}

func TestAStoppedStdDownloadSaysStopped(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)
	ctx, stop := context.WithCancel(project.got.ctx())

	halfStd(t, project, func(req *http.Request) {
		stop()
		<-req.Context().Done()
	})

	err := toolchainCmd(ctx, project.got.deps, []string{wordStd})
	code := finish(cmdToolchain, err, exitRefused)

	if code != exitCannotRun || !strings.HasPrefix(err.Error(), "stopped") {
		t.Errorf("exit %d: %v", code, err)
	}
}

func TestStdFilesStayWhileADownloadHoldsTheLock(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)

	err := project.std(t)
	if err != nil {
		t.Fatal(err)
	}

	lock := filepath.Join(filepath.Dir(project.cache), toolchain.StdLock)

	release, busy := projlock.Try(lock, "rtly toolchain")
	if busy != "" {
		t.Fatal(busy)
	}

	defer release()

	err = stdCache(project.got.deps, cacheClean)
	if err == nil {
		err = project.std(t, wordOff)
	}

	_, kept := os.Stat(project.cache)
	if err != nil || kept != nil || !strings.Contains(project.got.errs.String(), "downloading") {
		t.Errorf("%v %v %s", err, kept, project.got.errs)
	}
}

func TestAnOlderStdGoesOnceTheNewerOneIsInPlace(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)
	older := filepath.Join(filepath.Dir(project.cache), "0.0.1")
	newer := filepath.Join(filepath.Dir(project.cache), "99.0.0")

	for _, dir := range []string{older, newer} {
		err := os.MkdirAll(dir, 0o750)
		if err != nil {
			t.Fatal(err)
		}
	}

	err := project.std(t)
	if err != nil {
		t.Fatal(err)
	}

	_, gone := os.Stat(older)
	_, kept := os.Stat(newer)

	if !os.IsNotExist(gone) || kept != nil {
		t.Fatal(gone, kept)
	}

	err = project.std(t, wordOff)
	if err != nil {
		t.Fatal(err)
	}

	_, left := os.Stat(newer)
	if !os.IsNotExist(left) {
		t.Error("std off left a copy:", left)
	}
}

func TestStdOnWindowsSaysWhereToRunIt(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)
	ctx := context.WithValue(project.got.ctx(), machineKey{},
		machine{goos: osWindows, goarch: goarchAMD64, cpuinfo: "", meminfo: ""})

	err := toolchainCmd(ctx, project.got.deps, []string{wordStd})
	if code := finish(cmdToolchain, err, exitRefused); code != exitUnsupported ||
		!strings.Contains(err.Error(), "run rtly toolchain std in WSL 2 or on Linux") {
		t.Errorf("exit %d: %v", code, err)
	}
}

func TestPackSaysAFolderWithoutBazelClaimsNothing(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, "rattlery.json", `{"name":"github.com/acme/widgets","version":"1.0.0",`+
		`"description":"d","license":"MIT"}`)
	put(t, "antt-project.json", "{}")
	put(t, "proofs/Lib.antt", "")

	_, said, errText := runCLI(
		t,
		cmdPack,
		"--out",
		t.TempDir(),
		"--name",
		"github.com/acme/widgets",
		"--version",
		"1.0.0",
		"--description",
		"d",
		"--license",
		"MIT",
		"--toolchain",
		"sha256:"+strings.Repeat("0", 64),
	)
	if !strings.Contains(said+errText, "since this folder has no MODULE.bazel") {
		t.Errorf("%s%s", said, errText)
	}
}

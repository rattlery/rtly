//go:build e2e

package e2e_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/hub"
)

const claimsJSON = `{"rattlec":"0.14.2","compiler_hash":"sha256:` +
	`abababababababababababababababababababababababababababababababab",` +
	`"properties":[{"name":"terminates parse","status":"proved"}],"axioms":0,"holes":0,` +
	`"unproved_modules":[],"contract_share":0.5}`

func goBuild(t *testing.T, dir, out, ldflags, pkg string) string {
	t.Helper()

	exe := filepath.Join(t.TempDir(), out)
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}

	args := []string{"build", "-o", exe}
	if ldflags != "" {
		args = append(args, "-ldflags", ldflags)
	}

	//nolint:gosec // runs a binary this test built
	cmd := exec.CommandContext(t.Context(), "go", append(args, pkg)...)
	cmd.Dir = dir

	cmd.Env = append(os.Environ(), "GOMAXPROCS=4", "GOFLAGS=-p=2")

	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build %s: %v\n%s", pkg, err, output)
	}

	return exe
}

func must(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()

	var config net.ListenConfig

	lis, err := config.Listen(t.Context(), "tcp", "127.0.0.1:0")
	must(t, err)

	addr := lis.Addr().String()
	must(t, lis.Close())

	return addr
}

func reply(t *testing.T, res http.ResponseWriter, body string) {
	t.Helper()

	_, err := res.Write([]byte(body))
	if err != nil {
		t.Error(err)
	}
}

func fakeGitHub(t *testing.T) string {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(res http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/user":
			reply(t, res, `{"login":"Alice","id":11}`)
		case "/user/orgs":
			reply(t, res, `[]`)
		default:
			http.NotFound(res, req)
		}
	}))
	t.Cleanup(srv.Close)

	return srv.URL
}

func keyLine(out, name string) string {
	for line := range strings.SplitSeq(out, "\n") {
		if rest, ok := strings.CutPrefix(line, name+" "); ok {
			return strings.TrimSpace(rest)
		}
	}

	return ""
}

func makeArchive(t *testing.T, name, version string) []byte {
	t.Helper()

	files := fstest.MapFS{
		"src/main.rtl": {Data: []byte("s"), Mode: 0, ModTime: time.Time{}, Sys: nil},
	}

	var sources bytes.Buffer

	err := archive.Write(&sources, files)
	if err != nil {
		t.Fatal(err)
	}

	source, err := archive.SourceHash(sources.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	man := manifest.Manifest{
		Name: name, Version: version, Description: "Geometry", License: "MIT",
		Toolchain: manifest.Hash([]byte("tc")), Deps: []manifest.Dep{},
		CacheKey: "", Keywords: nil,
		Files: []manifest.File{{Role: "source", Hash: source.Hash, Size: source.Size}},
	}

	key, code := manifest.CacheKey(man)
	if code != "" {
		t.Fatal(code)
	}

	man.CacheKey = key

	data, err := manifest.Encode(man)
	if err != nil {
		t.Fatal(err)
	}

	files["rattlery.json"] = &fstest.MapFile{Data: data, Mode: 0, ModTime: time.Time{}, Sys: nil}

	var tarBuf bytes.Buffer

	err = archive.Write(&tarBuf, files)
	if err != nil {
		t.Fatal(err)
	}

	var zipped bytes.Buffer

	zw := gzip.NewWriter(&zipped)
	_, err = zw.Write(tarBuf.Bytes())
	must(t, err)
	must(t, zw.Close())

	return zipped.Bytes()
}

type testHub struct {
	apiURL, noteKey, hybridKey string
}

func startHub(t *testing.T, server, githubURL, storeDir, filesURL string) testHub {
	t.Helper()

	hubExe := goBuild(t, server, "hub", "", "./cmd/hub")
	keyExe := goBuild(t, server, "hubkey", "", "./cmd/hubkey")
	root := t.TempDir()
	keysDir := filepath.Join(root, "keys")

	//nolint:gosec // runs a binary this test built
	out, err := exec.CommandContext(t.Context(), keyExe, "-out", keysDir).CombinedOutput()
	if err != nil {
		t.Fatalf("hubkey: %v\n%s", err, out)
	}

	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	//nolint:gosec // runs a binary this test built
	cmd := exec.CommandContext(ctx, hubExe)

	cmd.Env = append(os.Environ(),
		"HUB_DB="+filepath.Join(root, "hub.db"), "HUB_KEYS_DIR="+keysDir,
		"HUB_LOG_DIR="+filepath.Join(root, "log"), "HUB_STORE_DIR="+storeDir,
		"HUB_LISTEN="+addr, "HUB_API_HOST=127.0.0.1", "HUB_SITE_HOST=localhost",
		"HUB_FILES_URL="+filesURL, "GITHUB_CLIENT_ID=cid", "HUB_GITHUB_API="+githubURL,
	)

	var logs bytes.Buffer

	cmd.Stdout, cmd.Stderr = &logs, &logs

	err = cmd.Start()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		cancel()

		err := cmd.Wait()
		if err != nil {
			t.Log("hub stopped:", err)
		}

		if t.Failed() {
			t.Logf("hub log:\n%s", logs.String())
		}
	})

	apiURL := "http://" + addr

	waitFor(t, apiURL+"/health")

	noteKey, hybridKey := keyLine(string(out), "note_key"), keyLine(string(out), "hybrid_key")
	if noteKey == "" || hybridKey == "" {
		t.Fatal("hubkey printed no keys")
	}

	return testHub{apiURL: apiURL, noteKey: noteKey, hybridKey: hybridKey}
}

func waitFor(t *testing.T, url string) {
	t.Helper()

	for range 100 {
		resp, err := http.Get(url) //nolint:noctx,gosec // local test server
		if err == nil {
			must(t, resp.Body.Close())

			if resp.StatusCode == http.StatusOK {
				return
			}
		}

		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("%s never answered", url)
}

func runRtly(t *testing.T, want int, exe, dir string, env []string, args ...string) string {
	t.Helper()

	//nolint:gosec // runs a binary this test built
	cmd := exec.CommandContext(t.Context(), exe, args...)
	cmd.Dir = dir

	cmd.Env = append(os.Environ(), env...)

	out, err := cmd.CombinedOutput()
	code := 0

	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exit.ExitCode()
	} else {
		must(t, err)
	}

	if code != want {
		t.Fatalf("%v exited %d, want %d\n%s", args, code, want, out)
	}

	return string(out)
}

func publishGeo(t *testing.T, apiURL string) hub.Published {
	t.Helper()

	ctx := t.Context()
	client := &hub.Client{Base: apiURL, HTTP: http.DefaultClient}

	pass, err := client.LoginGitHub(ctx, "gho_x", false)
	must(t, err)

	published, err := client.Publish(
		ctx,
		pass.Token,
		makeArchive(t, "alice/geo", "1.0.0"),
		[]byte(claimsJSON),
		"",
	)
	must(t, err)

	return published
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()

	server := os.Getenv("RTLY_E2E_SERVER")
	if server == "" {
		t.Skip("set RTLY_E2E_SERVER to a server checkout")
	}

	storeDir := t.TempDir()
	files := httptest.NewServer(http.FileServer(http.Dir(storeDir)))
	t.Cleanup(files.Close)

	started := startHub(t, server, fakeGitHub(t), storeDir, files.URL)
	apiURL, noteKey, hybridKey := started.apiURL, started.noteKey, started.hybridKey

	ldflags := fmt.Sprintf(
		"-X github.com/rattlery/rtly/internal/hubkeys.HybridKeyText=%s "+
			"-X github.com/rattlery/rtly/internal/hubkeys.NoteKeyText=%s", hybridKey, noteKey)
	rtly := goBuild(t, "../..", "rtly", ldflags, "./cmd/rtly")

	published := publishGeo(t, apiURL)

	env := append(
		make([]string, 0, 4),
		"RTLY_HUB="+apiURL,
		"RTLY_FILES="+files.URL,
		"RTLY_CACHE="+t.TempDir(),
	)
	project := t.TempDir()

	out := runRtly(t, 0, rtly, project, env, "add", "alice/geo")

	unpacked := filepath.Join(project, ".rtly", "pkgs", "alice", "geo", "1.0.0", "src", "main.rtl")

	_, err := os.Stat(unpacked)
	if err != nil {
		t.Fatalf("package not unpacked: %v\n%s", err, out)
	}

	//nolint:gosec // path inside the test's own temp folder
	lockText, err := os.ReadFile(filepath.Join(project, "rtly.lock"))
	if err != nil || !strings.Contains(string(lockText), published.SHA256) {
		t.Fatalf("lock %q: %v", lockText, err)
	}

	runRtly(t, 0, rtly, project, env, "verify")
	must(t, os.RemoveAll(filepath.Join(project, ".rtly", "pkgs")))
	runRtly(t, 0, rtly, project, env, "fetch")

	_, err = os.Stat(unpacked)
	if err != nil {
		t.Fatalf("fetch did not restore the package: %v", err)
	}

	runRtly(t, 1, rtly, project, env, "add", "alice/missing")

	checkTamper(t, rtly, project, env, filepath.Join(storeDir, "a", published.SHA256))
}

func checkTamper(t *testing.T, rtly, project string, env []string, stored string) {
	t.Helper()

	//nolint:gosec // path inside the test's own temp folder
	data, err := os.ReadFile(stored)
	must(t, err)
	//nolint:gosec // path inside the test's own temp folder
	must(t, os.WriteFile(stored, append(data, 0), 0o600))

	runRtly(t, 0, rtly, project, env, "verify")
	runRtly(t, 3, rtly, project, append(env, "RTLY_CACHE="+t.TempDir()), "verify")
}

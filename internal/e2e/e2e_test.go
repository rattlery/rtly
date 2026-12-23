//go:build e2e

package e2e_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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

	cmd := exec.Command("go", append(args, pkg)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOMAXPROCS=4", "GOFLAGS=-p=2")

	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("build %s: %v\n%s", pkg, err, output)
	}

	return exe
}

func freeAddr(t *testing.T) string {
	t.Helper()

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	defer lis.Close()

	return lis.Addr().String()
}

func fakeGitHub(t *testing.T) string {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/user":
			_, _ = io.WriteString(w, `{"login":"Alice","id":11}`)
		case "/user/orgs":
			_, _ = io.WriteString(w, `[]`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	return srv.URL
}

func keyLine(out, name string) string {
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(line, name+" "); ok {
			return strings.TrimSpace(rest)
		}
	}

	return ""
}

func makeArchive(t *testing.T, name, version string, source []byte) []byte {
	t.Helper()

	files := fstest.MapFS{"src/main.rtl": {Data: source}}

	var sources bytes.Buffer

	err := archive.Write(&sources, files)
	if err != nil {
		t.Fatal(err)
	}

	hash, err := archive.SourceHash(sources.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	man := manifest.Manifest{
		Name: name, Version: version, Description: "Geometry", License: "MIT",
		Toolchain: manifest.Hash([]byte("tc")), Deps: []manifest.Dep{},
		Files: []manifest.File{{Role: "source", Hash: hash.Hash, Size: hash.Size}},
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

	files["rattlery.json"] = &fstest.MapFile{Data: data}

	var tarBuf bytes.Buffer

	err = archive.Write(&tarBuf, files)
	if err != nil {
		t.Fatal(err)
	}

	var zipped bytes.Buffer

	zw, err := gzip.NewWriterLevel(&zipped, gzip.NoCompression)
	if err != nil {
		t.Fatal(err)
	}

	_, _ = zw.Write(tarBuf.Bytes())
	_ = zw.Close()

	return zipped.Bytes()
}

func startHub(
	t *testing.T,
	server, githubURL, storeDir, filesURL string,
) (apiURL, noteKey, hybridKey string) {
	t.Helper()

	hubExe := goBuild(t, server, "hub", "", "./cmd/hub")
	keyExe := goBuild(t, server, "hubkey", "", "./cmd/hubkey")
	root := t.TempDir()
	keysDir := filepath.Join(root, "keys")

	out, err := exec.Command(keyExe, "-out", keysDir).CombinedOutput()
	if err != nil {
		t.Fatalf("hubkey: %v\n%s", err, out)
	}

	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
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
		_ = cmd.Wait()

		if t.Failed() {
			t.Logf("hub log:\n%s", logs.String())
		}
	})

	apiURL = "http://" + addr

	waitFor(t, apiURL+"/health")

	rename := exec.Command(hubExe, "full-names-rename")
	rename.Env = cmd.Env

	renamed, err := rename.CombinedOutput()
	if err != nil {
		t.Fatalf("full names: %v\n%s", err, renamed)
	}

	return apiURL, keyLine(string(out), "note_key"), keyLine(string(out), "hybrid_key")
}

func waitFor(t *testing.T, url string) {
	t.Helper()

	for range 100 {
		resp, err := http.Get(url) //nolint:noctx,gosec // local test server
		if err == nil {
			_ = resp.Body.Close()

			if resp.StatusCode == http.StatusOK {
				return
			}
		}

		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("%s never answered", url)
}

func runRtly(t *testing.T, exe, dir string, env []string, args ...string) (int, string) {
	t.Helper()

	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)

	out, err := cmd.CombinedOutput()

	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), string(out)
	}

	if err != nil {
		t.Fatal(err)
	}

	return 0, string(out)
}

type rig struct {
	client *hub.Client
	pass   string
	rtly   string
	env    []string
	store  string
	asked  func(path string) bool
}

func newRig(t *testing.T, server string) rig {
	t.Helper()

	var (
		lock  sync.Mutex
		paths = map[string]bool{}
	)

	storeDir := t.TempDir()
	served := http.FileServer(http.Dir(storeDir))
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		paths[r.URL.Path] = true
		lock.Unlock()

		served.ServeHTTP(w, r)
	}))
	t.Cleanup(files.Close)

	apiURL, noteKey, hybridKey := startHub(t, server, fakeGitHub(t), storeDir, files.URL)

	if noteKey == "" || hybridKey == "" {
		t.Fatal("hubkey printed no keys")
	}

	ldflags := fmt.Sprintf(
		"-X github.com/rattlery/rtly/internal/hubkeys.HybridKeyText=%s "+
			"-X github.com/rattlery/rtly/internal/hubkeys.NoteKeyText=%s", hybridKey, noteKey)
	client := &hub.Client{Base: apiURL, HTTP: http.DefaultClient}

	pass, err := client.LoginGitHub(context.Background(), "gho_x", false)
	if err != nil {
		t.Fatal(err)
	}

	return rig{
		client: client,
		pass:   pass.Token,
		store:  storeDir,
		rtly:   goBuild(t, "../..", "rtly", ldflags, "./cmd/rtly"),
		env: []string{
			"RTLY_HUB=" + apiURL,
			"RTLY_FILES=" + files.URL,
			"RTLY_CACHE=" + t.TempDir(),
		},
		asked: func(path string) bool {
			lock.Lock()
			defer lock.Unlock()

			return paths[path]
		},
	}
}

func (r *rig) publish(t *testing.T, name string, source []byte) (hub.Published, error) {
	t.Helper()

	return r.client.Publish(
		context.Background(), r.pass, makeArchive(t, name, "1.0.0", source), []byte(claimsJSON), "",
	)
}

func eachHub(t *testing.T, run func(t *testing.T, server string, packs bool)) {
	t.Helper()

	server := os.Getenv("RTLY_E2E_SERVER")
	if server == "" {
		t.Skip("set RTLY_E2E_SERVER to a server checkout")
	}

	t.Run("hub", func(t *testing.T) { run(t, server, true) })

	if old := os.Getenv("RTLY_E2E_OLD_SERVER"); old != "" {
		t.Run("hub without packed copies", func(t *testing.T) { run(t, old, false) })
	}
}

func TestLargePackages(t *testing.T) {
	eachHub(t, func(t *testing.T, server string, packs bool) {
		r := newRig(t, server)
		source := bytes.Repeat([]byte("a line of source\n"), 4<<20/17)

		big, err := r.publish(t, "github.com/alice/big", source)
		if err != nil {
			t.Fatal(err)
		}

		plain := "/a/" + big.SHA256
		packed := plain + ".zst"

		for range 1200 {
			if _, err = os.Stat(filepath.Join(r.store, packed)); !packs || err == nil {
				break
			}

			time.Sleep(100 * time.Millisecond)
		}

		time.Sleep(time.Second)

		project := t.TempDir()

		code, out := runRtly(t, r.rtly, project, r.env, "add", "github.com/alice/big")
		if code != 0 {
			t.Fatalf("add exit %d\n%s", code, out)
		}

		got, err := os.ReadFile(filepath.Join(
			project, ".rtly", "pkgs", "github.com", "alice", "big", "1.0.0", "src", "main.rtl",
		))
		if err != nil || !bytes.Equal(got, source) {
			t.Fatalf("unpacked %d bytes: %v", len(got), err)
		}

		if r.asked(packed) != packs || r.asked(plain) == packs {
			t.Fatalf("packed copy %v, plain archive %v", r.asked(packed), r.asked(plain))
		}

		_, err = r.publish(t, "github.com/alice/huge", bytes.Repeat([]byte("large"), 21_000_000))

		var refused *hub.RefusedError
		if packs && err != nil || !packs && !errors.As(err, &refused) {
			t.Fatalf("upload over the limit: %v", err)
		}
	})
}

func TestRoundTrip(t *testing.T) {
	eachHub(t, func(t *testing.T, server string, _ bool) { roundTrip(t, server) })
}

func roundTrip(t *testing.T, server string) {
	t.Helper()

	r := newRig(t, server)
	rtly, env, storeDir := r.rtly, r.env, r.store

	published, err := r.publish(t, "github.com/alice/geo", []byte("s"))
	if err != nil {
		t.Fatal(err)
	}

	project := t.TempDir()

	code, out := runRtly(t, rtly, project, env, "add", "github.com/alice/geo")
	if code != 0 {
		t.Fatalf("add exit %d\n%s", code, out)
	}

	unpacked := filepath.Join(
		project,
		".rtly",
		"pkgs",
		"github.com",
		"alice",
		"geo",
		"1.0.0",
		"src",
		"main.rtl",
	)

	_, err = os.Stat(unpacked)
	if err != nil {
		t.Fatalf("package not unpacked: %v\n%s", err, out)
	}

	lockText, err := os.ReadFile(filepath.Join(project, "rtly.lock"))
	if err != nil || !strings.Contains(string(lockText), published.SHA256) {
		t.Fatalf("lock %q: %v", lockText, err)
	}

	code, out = runRtly(t, rtly, project, env, "verify")
	if code != 0 {
		t.Fatalf("verify exit %d\n%s", code, out)
	}

	err = os.RemoveAll(filepath.Join(project, ".rtly", "pkgs"))
	if err != nil {
		t.Fatal(err)
	}

	code, out = runRtly(t, rtly, project, env, "fetch")
	if code != 0 {
		t.Fatalf("fetch exit %d\n%s", code, out)
	}

	_, err = os.Stat(unpacked)
	if err != nil {
		t.Fatalf("fetch did not restore the package: %v", err)
	}

	code, _ = runRtly(t, rtly, project, env, "add", "github.com/alice/missing")
	if code != 1 {
		t.Fatalf("add of a missing package exited %d, want 1", code)
	}

	stored := filepath.Join(storeDir, "a", published.SHA256)

	data, err := os.ReadFile(stored)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(stored, append(data, 0), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	code, out = runRtly(t, rtly, project, env, "verify")
	if code != 0 {
		t.Fatalf("verify from a sound cache exited %d, want 0\n%s", code, out)
	}

	code, out = runRtly(t, rtly, project, append(env, "RTLY_CACHE="+t.TempDir()), "verify")
	if code != 3 {
		t.Fatalf("verify of a tampered archive exited %d, want 3\n%s", code, out)
	}
}

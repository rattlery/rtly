//go:build e2e

package e2e_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

// hubLog keeps what the hub prints and sends on the address that it says it listens on.
type hubLog struct {
	addr  chan string
	text  bytes.Buffer
	mu    sync.Mutex
	found bool
}

var listening = regexp.MustCompile(`listening addr=(\S+)\n`)

func (l *hubLog) Write(data []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	_, _ = l.text.Write(data)

	if match := listening.FindSubmatch(l.text.Bytes()); match != nil && !l.found {
		l.found = true
		l.addr <- string(match[1])
	}

	return len(data), nil
}

func (l *hubLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.text.String()
}

func (l *hubLog) listensOn(t *testing.T) string {
	t.Helper()

	select {
	case addr := <-l.addr:
		return addr
	case <-time.After(time.Minute):
		t.Fatalf("the hub did not say where it listens:\n%s", l)

		return ""
	}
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

func makeArchive(t *testing.T, name string, source []byte) []byte {
	t.Helper()

	files := fstest.MapFS{
		"src/main.rtl": {Data: source, Mode: 0, ModTime: time.Time{}, Sys: nil},
	}

	var sources bytes.Buffer

	err := archive.Write(&sources, files)
	if err != nil {
		t.Fatal(err)
	}

	sum, err := archive.SourceHash(sources.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	man := manifest.Manifest{
		Name: name, Version: "1.0.0", Description: "Geometry", License: "MIT",
		Toolchain: manifest.Hash([]byte("tc")), Deps: []manifest.Dep{},
		CacheKey: "", Keywords: nil,
		Files: []manifest.File{{Role: "source", Hash: sum.Hash, Size: sum.Size}},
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

	zw, err := gzip.NewWriterLevel(&zipped, gzip.NoCompression)
	must(t, err)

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

	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	//nolint:gosec // runs a binary this test built
	cmd := exec.CommandContext(ctx, hubExe)

	cmd.Env = append(os.Environ(),
		"HUB_DB="+filepath.Join(root, "hub.db"), "HUB_KEYS_DIR="+keysDir,
		"HUB_LOG_DIR="+filepath.Join(root, "log"), "HUB_STORE_DIR="+storeDir,
		"HUB_LISTEN=127.0.0.1:0", "HUB_API_HOST=127.0.0.1", "HUB_SITE_HOST=localhost",
		"HUB_FILES_URL="+filesURL, "GITHUB_CLIENT_ID=cid", "HUB_GITHUB_API="+githubURL,
	)

	logs := &hubLog{addr: make(chan string, 1)} //nolint:exhaustruct_v5 // the rest starts empty

	cmd.Stdout, cmd.Stderr = logs, logs

	err = cmd.Start()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		cancel()

		waitErr := cmd.Wait()
		if waitErr != nil {
			t.Log("hub stopped:", waitErr)
		}

		if t.Failed() {
			t.Logf("hub log:\n%s", logs.String())
		}
	})

	addr := logs.listensOn(t)
	apiURL := "http://" + addr

	waitFor(t, apiURL+"/health")

	// The admin commands dial HUB_LISTEN, and the last value of a variable wins.
	useFullNames(t, hubExe, append(cmd.Env, "HUB_LISTEN="+addr))

	noteKey, hybridKey := keyLine(string(out), "note_key"), keyLine(string(out), "hybrid_key")
	if noteKey == "" || hybridKey == "" {
		t.Fatal("hubkey printed no keys")
	}

	return testHub{apiURL: apiURL, noteKey: noteKey, hybridKey: hybridKey}
}

func useFullNames(t *testing.T, hubExe string, env []string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), hubExe, "full-names-rename")
	cmd.Env = env

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("full names: %v\n%s", err, out)
	}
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

type testServer struct {
	dir   string
	packs bool
}

type rig struct {
	client *hub.Client
	asked  *sync.Map
	pass   string
	rtly   string
	store  string
	env    []string
}

func newRig(t *testing.T, server string) rig {
	t.Helper()

	asked := new(sync.Map)
	storeDir := t.TempDir()
	served := http.FileServer(http.Dir(storeDir))
	files := httptest.NewServer(http.HandlerFunc(func(res http.ResponseWriter, req *http.Request) {
		asked.Store(req.URL.Path, true)
		served.ServeHTTP(res, req)
	}))
	t.Cleanup(files.Close)

	started := startHub(t, server, fakeGitHub(t), storeDir, files.URL)

	ldflags := fmt.Sprintf(
		"-X github.com/rattlery/rtly/internal/hubkeys.HybridKeyText=%s "+
			"-X github.com/rattlery/rtly/internal/hubkeys.NoteKeyText=%s",
		started.hybridKey, started.noteKey,
	)
	client := &hub.Client{Base: started.apiURL, HTTP: http.DefaultClient}

	pass, err := client.LoginGitHub(t.Context(), "gho_x", false)
	must(t, err)

	return rig{
		client: client, asked: asked, pass: pass.Token, store: storeDir,
		rtly: goBuild(t, "../..", "rtly", ldflags, "./cmd/rtly"),
		env: []string{
			"RTLY_HUB=" + started.apiURL,
			"RTLY_FILES=" + files.URL,
			"RTLY_CACHE=" + t.TempDir(),
		},
	}
}

func (r *rig) publish(t *testing.T, name string, source []byte) (hub.Published, error) {
	t.Helper()

	//nolint:wrapcheck // the test reads the error itself
	return r.client.Publish(
		t.Context(), r.pass, makeArchive(t, name, source), []byte(claimsJSON), "",
	)
}

func (r *rig) served(path string) bool {
	_, found := r.asked.Load(path)

	return found
}

func eachHub(t *testing.T, run func(t *testing.T, server testServer)) {
	t.Helper()

	server := os.Getenv("RTLY_E2E_SERVER")
	if server == "" {
		t.Skip("set RTLY_E2E_SERVER to a server checkout")
	}

	t.Run("hub", func(t *testing.T) {
		t.Parallel()
		run(t, testServer{dir: server, packs: true})
	})

	old := os.Getenv("RTLY_E2E_OLD_SERVER")
	if old == "" {
		return
	}

	t.Run("hub without packed copies", func(t *testing.T) {
		t.Parallel()
		run(t, testServer{dir: old, packs: false})
	})
}

func waitForFile(t *testing.T, path string) {
	t.Helper()

	for range 1200 {
		_, err := os.Stat(path)
		if err == nil {
			time.Sleep(time.Second)

			return
		}

		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("%s was never written", path)
}

func TestLargePackages(t *testing.T) {
	t.Parallel()
	eachHub(t, func(t *testing.T, server testServer) {
		t.Helper()

		made := newRig(t, server.dir)
		checkPackedCopy(t, server, &made)

		_, err := made.publish(
			t, "github.com/alice/huge", bytes.Repeat([]byte("large"), 21_000_000),
		)
		must(t, err)
	})
}

func checkPackedCopy(t *testing.T, server testServer, made *rig) {
	t.Helper()

	source := bytes.Repeat([]byte("a line of source\n"), 4<<20/17)

	big, err := made.publish(t, "github.com/alice/big", source)
	must(t, err)

	plain := "/a/" + big.SHA256
	packed := plain + ".zst"

	if server.packs {
		waitForFile(t, filepath.Join(made.store, packed))
	}

	project := t.TempDir()

	runRtly(t, 0, made.rtly, project, made.env, "add", "github.com/alice/big")

	got, err := os.ReadFile(filepath.Join(unpacked(project, "big"), "src", "main.rtl"))
	if err != nil || !bytes.Equal(got, source) {
		t.Fatalf("unpacked %d bytes: %v", len(got), err)
	}

	if made.served(packed) != server.packs || made.served(plain) == server.packs {
		t.Fatalf("packed copy %v, plain archive %v", made.served(packed), made.served(plain))
	}
}

func unpacked(project, name string) string {
	return filepath.Join(project, ".rtly", "pkgs", "github.com", "alice", name, "1.0.0")
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()
	eachHub(t, func(t *testing.T, server testServer) {
		t.Helper()
		roundTrip(t, server.dir)
	})
}

func roundTrip(t *testing.T, server string) {
	t.Helper()

	made := newRig(t, server)
	rtly, env := made.rtly, made.env

	published, err := made.publish(t, "github.com/alice/geo", []byte("s"))
	must(t, err)

	project := t.TempDir()
	out := runRtly(t, 0, rtly, project, env, "add", "github.com/alice/geo")
	source := filepath.Join(unpacked(project, "geo"), "src", "main.rtl")

	_, err = os.Stat(source)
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

	_, err = os.Stat(source)
	if err != nil {
		t.Fatalf("fetch did not restore the package: %v", err)
	}

	runRtly(t, 1, rtly, project, env, "add", "github.com/alice/missing")

	checkTamper(t, rtly, project, env, filepath.Join(made.store, "a", published.SHA256))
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

package lsp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/ide"
	"github.com/rattlery/rtly/internal/login"
	"github.com/zalando/go-keyring"
)

var none, program, example = *argsOf(""), *binArgs(), *exampleArgs() //nolint:gochecknoglobals // read only

func binArgs() *projectArgs {
	args := argsOf("")
	args.Bin = true

	return args
}

func exampleArgs() *projectArgs {
	args := argsOf("")
	args.Example = true

	return args
}

// desk is the two views over a real rtly and a hub that only stands in.
type desk struct {
	t        *testing.T
	projects *project
	out      *editorEnd
	dir      string
	feature  Feature
}

// editorEnd keeps what the server sends.
type editorEnd struct {
	kept strings.Builder
	mu   sync.Mutex
}

func (e *editorEnd) Write(data []byte) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	return e.kept.Write(data) //nolint:wrapcheck // a strings.Builder never fails
}

func newDesk(t *testing.T, hub http.HandlerFunc) *desk {
	t.Helper()

	stand := httptest.NewServer(hub)
	t.Cleanup(stand.Close)

	home := t.TempDir()
	for _, name := range []string{homeVariable, "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME"} {
		t.Setenv(name, home)
	}

	t.Setenv("RTLY_HUB", stand.URL)
	t.Setenv("RTLY_FILES", stand.URL)
	t.Setenv("RTLY_MIRROR", "")
	t.Setenv("RTLY_CACHE", filepath.Join(home, "cache"))
	keyring.MockInit()

	program := filepath.Join(t.TempDir(), "rtly.exe")
	//nolint:gosec // go, into a temp folder
	build := exec.CommandContext(t.Context(), "go", "build", "-ldflags", "-X main.version=1.2.3",
		"-o", program, "../../cmd/rtly")
	// The build keeps the machine's own caches, not those of the stand-in home.
	build.Env = append(build.Environ(), buildEnv...)

	out, err := build.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}

	dir := t.TempDir()
	server := New(
		"1.2.3",
		Child{leave: nil, Program: program, env: nil, grace: 0},
		bazel.ProjectDir,
	)
	end := &editorEnd{mu: sync.Mutex{}, kept: strings.Builder{}}
	server.folders, server.out = []string{dir}, end
	projects := newProjects(server)
	projects.can = func(string) Can {
		return Can{Trusted: true, Offline: false, Linux: false, Toolchain: false}
	}

	return &desk{t: t, projects: projects, feature: projects.feature(), dir: dir, out: end}
}

var buildEnv = goCaches() //nolint:gochecknoglobals // read before a test moves HOME

func goCaches() []string {
	out, err := exec.CommandContext(context.Background(), "go", "env", "-json", "GOCACHE", "GOMODCACHE", "GOPATH").
		Output()
	if err != nil {
		return nil
	}

	var set map[string]string

	if json.Unmarshal(out, &set) != nil {
		return nil
	}

	var env []string
	for name, value := range set {
		env = append(env, name+"="+value)
	}

	return env
}

func (bench *desk) run(command string, args projectArgs) (any, error) {
	bench.t.Helper()

	if args.Folder == "" {
		args.Folder = fileURI(bench.dir)
	}

	raw, err := json.Marshal(map[string]any{"command": command, "arguments": []any{args}})
	if err != nil {
		bench.t.Fatal(err)
	}

	return bench.feature.Commands[command](bench.t.Context(), raw)
}

func (bench *desk) must(command string, args projectArgs) string {
	bench.t.Helper()

	reply, err := bench.run(command, args)
	if err != nil {
		bench.t.Fatal(command, err)
	}

	return asJSON(bench.t, reply)
}

//nolint:nonamedreturns // gocritic asks for names
func (bench *desk) view(id string) (page Page, text string) {
	bench.t.Helper()

	page, err := bench.feature.Views[id](
		bench.t.Context(),
		ViewAsk{Position: nil, ID: id, URI: "", Node: ""},
	)
	if err != nil {
		bench.t.Fatal(err)
	}

	return page, asJSON(bench.t, page)
}

func (bench *desk) sent() string {
	bench.projects.server.flush()
	bench.out.mu.Lock()
	defer bench.out.mu.Unlock()

	return bench.out.kept.String()
}

func asJSON(t *testing.T, value any) string {
	t.Helper()

	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

func holds(t *testing.T, text string, parts ...string) {
	t.Helper()

	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("no %q in %s", part, text)
		}
	}
}

func fixture(t *testing.T, dir string) {
	t.Helper()

	err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "project")))
	if err != nil {
		t.Fatal(err)
	}
}

func readOnly(t *testing.T) http.HandlerFunc {
	t.Helper()

	return func(res http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			t.Error("the hub was written to:", req.Method, req.URL.Path)
		}

		http.NotFound(res, req)
	}
}

//nolint:paralleltest // newDesk sets the environment
func TestADryRunSendsNothing(t *testing.T) {
	bench := newDesk(t, readOnly(t))
	fixture(t, bench.dir)

	reply := bench.must(cmdDryRun, none)
	holds(t, reply, `"dry_run":true`, "src/lib.rt", `"claims":2`)

	_, view := bench.view("publish")
	holds(t, view, "github.com/example/hello 0.1.0", "src/lib.rt (", "2 stated in the source",
		"there is no LICENSE file")
}

func TestADryRunStatesClaimsOnlyAsKnown(t *testing.T) {
	t.Parallel()

	for _, one := range []struct{ reply, said string }{
		{`{"claims":2,"claims_note":"n"}`, "2 stated in the source"},
		{`{"claims_note":"n"}`, "known only after the build"},
		{`{}`, "none, this version claims no proofs"},
		{`{"error":{"message":"m"}}`, ""},
	} {
		var got string

		for _, node := range dryNodes(json.RawMessage(one.reply)) {
			if node.ID == "claims" {
				got = node.Detail
			}
		}

		if got != one.said {
			t.Error(one.reply, got)
		}
	}
}

//nolint:paralleltest // newDesk sets the environment
func TestPublishFromCIIsShownBeforeItIsWritten(t *testing.T) {
	bench := newDesk(t, readOnly(t))
	fixture(t, bench.dir)

	for _, line := range [][]string{
		{"init", "-q"}, {"remote", "add", "origin", "https://github.com/example/hello.git"},
	} {
		git := exec.CommandContext(t.Context(), "git", line...) //nolint:gosec // fixed words
		git.Dir = bench.dir

		out, err := git.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
	}

	for _, one := range []struct {
		first string
		linux bool
	}{{"dry", true}, {"ci", false}} {
		bench.projects.can = func(string) Can {
			return Can{Trusted: true, Offline: false, Linux: one.linux, Toolchain: false}
		}
		bench.feature = bench.projects.feature()

		page, _ := bench.view("publish")
		if page.Nodes[0].ID != one.first || page.Markdown != "" {
			t.Fatal("first where Linux is", one.linux, asJSON(t, page))
		}

		holds(t, asJSON(t, page), `"Set up publishing from CI"`)
	}

	bench.must(cmdCIPreview, none)

	workflow := filepath.Join(bench.dir, ".github", "workflows", "rattlery.yml")

	_, err := os.Stat(workflow)
	if !os.IsNotExist(err) {
		t.Fatal("the preview wrote the workflow")
	}

	page, _ := bench.view("publish")
	write := page.Nodes[0].Acts[len(page.Nodes[0].Acts)-1]

	if write.Command != cmdCIWrite || write.Ask == "" {
		t.Fatal("no question before the write:", asJSON(t, page))
	}

	bench.must(cmdCIWrite, none)

	written, err := os.ReadFile(workflow) //nolint:gosec // a temp folder
	if err != nil {
		t.Fatal(err)
	}

	holds(t, page.Markdown, strings.ReplaceAll(string(written), "\r\n", "\n"))
}

//nolint:paralleltest // newDesk sets the environment
func TestANewProjectAndTheExampleReadWithoutASlip(t *testing.T) {
	bench := newDesk(t, readOnly(t))

	for _, args := range []projectArgs{none, program, example, example} {
		var made projectMade

		err := json.Unmarshal([]byte(bench.must(cmdNewProject, args)), &made)
		if err != nil {
			t.Fatal(err)
		}

		path, _ := PathOf(made.File)

		text, err := os.ReadFile(path) //nolint:gosec // a temp folder
		if err != nil {
			t.Fatal(err)
		}

		if read := ide.Read(path, string(text)); len(read.Broken) > 0 {
			t.Error(path, read.Broken)
		}

		holds(t, bench.sent(), "window/showDocument", made.File)
	}

	_, err := bench.run(cmdNewProject, *argsOf(fileURI(t.TempDir())))
	if err == nil {
		t.Error("made a project outside the open folders")
	}
}

//nolint:paralleltest // newDesk sets the environment
func TestTheProjectViewAsksBeforeItWrites(t *testing.T) {
	bench := newDesk(t, readOnly(t))
	fixture(t, bench.dir)

	page, _ := bench.view("project")
	free := []string{cmdDoctor}

	for _, node := range page.Nodes {
		for _, one := range node.Acts {
			example := strings.Contains(string(one.Args), `"example":true`)
			if one.Ask == "" && !example && !slices.Contains(free, one.Command) {
				t.Error("no question before", one.Title)
			}

			if bench.feature.Commands[one.Command] == nil {
				t.Error("no such command:", one.Command)
			}
		}
	}
}

//nolint:paralleltest // newDesk sets the environment
func TestTheProjectViewRunsItsCommands(t *testing.T) {
	bench := newDesk(t, readOnly(t))
	fixture(t, bench.dir)

	bench.must(cmdDoctor, none)
	bench.must(cmdToolchainPin, *pinArgs("", "0.1.1"))
	bench.must(cmdVendor, none)
	bench.must(cmdCacheClean, none)
	holds(t, bench.must(cmdLogout, none), "No remembered login")

	_, view := bench.view("project")
	holds(t, view, "pinned to 0.1.1", "machine/0", "not logged in")

	// Without rtly.lock there is nothing to list, and rtly's own words say so.
	_, err := bench.run(cmdSbom, none)
	if err == nil || !strings.Contains(err.Error(), "rtly.lock") {
		t.Error("sbom:", err)
	}

	err = os.WriteFile(filepath.Join(bench.dir, "rtly.lock"), nil, sbomPerm)
	if err != nil {
		t.Fatal(err)
	}

	bench.must(cmdSbom, none)

	bill, err := os.ReadFile(filepath.Join(bench.dir, sbomFile))
	if err != nil {
		t.Fatal(err)
	}

	holds(t, string(bill), "CycloneDX")
}

//nolint:paralleltest // newDesk sets the environment
func TestALoginShowsItsCodeAndOpensNoBrowserByItself(t *testing.T) {
	approve := make(chan struct{})
	done := sync.OnceFunc(func() { close(approve) })
	bench := newDesk(t, func(res http.ResponseWriter, req *http.Request) {
		replies := map[string]string{
			"/v0/config": `{"github_client_id":"id","scope":"read:user"}`,
			"/v0/login":  `{"pass":"p","login":"octo"}`,
			"/login/device/code": `{"device_code":"d","user_code":"AB-12",` +
				`"verification_uri":"https://github.com/login/device","expires_in":60}`,
			"/login/oauth/access_token": `{"access_token":"t"}`,
		}

		if req.URL.Path == "/login/oauth/access_token" {
			select {
			case <-approve:
			case <-req.Context().Done():
			}
		}

		_, _ = io.WriteString(res, replies[req.URL.Path]) //nolint:errcheck // a test
	})
	t.Cleanup(done)

	hub := os.Getenv("RTLY_HUB")
	bench.projects.tune = func(runner *login.Login) { runner.GitHub, runner.Poll = hub, time.Millisecond }

	bench.must(cmdLogin, none)

	_, view := bench.view("project")
	holds(t, view, "enter AB-12 at https://github.com/login/device", cmdLoginOpen)

	if strings.Contains(bench.sent(), "showDocument") {
		t.Fatal("a browser opened without a click")
	}

	bench.must(cmdLoginOpen, none)
	holds(t, bench.sent(), "window/showDocument", `"external":true`)
	done()
	bench.projects.server.work.Wait()

	_, view = bench.view("project")
	holds(t, view, "logged in as octo")
}

//nolint:paralleltest // newDesk sets the environment
func TestAnUntrustedFolderStartsNothing(t *testing.T) {
	bench := newDesk(t, readOnly(t))
	fixture(t, bench.dir)

	// The server was never told that it may trust the folder.
	bench.projects.can = bench.projects.server.Can
	bench.feature = bench.projects.feature()
	free := []string{cmdLogin, cmdLoginOpen, cmdLogout}

	for command := range bench.feature.Commands {
		_, err := bench.run(command, none)
		refused := err != nil && strings.Contains(err.Error(), "trust the folder")

		if refused == slices.Contains(free, command) {
			t.Error(command, "refused:", refused, err)
		}
	}

	_, err := bench.feature.Commands[cmdDoctor](t.Context(), []byte(`{"arguments":[{}]}`))
	if err != nil {
		t.Error("doctor without a folder:", err)
	}
}

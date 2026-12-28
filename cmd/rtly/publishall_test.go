package main

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
	"github.com/zalando/go-keyring"
)

const (
	allApp = "github.com/acme/app"
	base   = "zbase"
)

// One repository is built per kind of hub. allRepo sets variables, so no two tests share it at once.
var madeRepos = map[string]string{} //nolint:gochecknoglobals // built once per run

type allHub struct {
	// released holds the index row of each package the hub already has.
	released map[string]string
	// down is an index path the hub fails at, with status or else 500.
	down string
	// lists is the index row of zbase once its upload has arrived.
	lists        string
	status, sent int
	// refused and unlogged number an upload, counting from one.
	refused, unlogged int
	limited           int //exhaustruct:optional
}

func (h *allHub) serve(t *testing.T, resp http.ResponseWriter, req *http.Request) {
	t.Helper()

	if h.down != "" && req.URL.Path == h.down {
		resp.WriteHeader(cmp.Or(h.status, http.StatusInternalServerError))

		return
	}

	if row := h.released[strings.TrimPrefix(req.URL.Path, "/index/")]; row != "" {
		reply(t, resp, row)

		return
	}

	if !strings.HasSuffix(req.URL.Path, "/publish") {
		if h.unlogged > 0 && h.sent >= h.unlogged {
			reply(t, resp, "garbage")

			return
		}

		http.NotFound(resp, req)

		return
	}

	h.sent++

	h.list()
	h.answer(t, resp)
}

func (h *allHub) answer(t *testing.T, resp http.ResponseWriter) {
	t.Helper()

	switch h.sent {
	case h.limited:
		resp.Header().Set("Retry-After", "600")
		resp.WriteHeader(http.StatusTooManyRequests)
		reply(t, resp, `{"error":"RATE_LIMITED","message":"the limit is reached"}`)
	case h.refused:
		resp.WriteHeader(http.StatusForbidden)
	case h.unlogged:
		reply(t, resp, `{"name":"github.com/acme/mono","version":"1.0.0","index":5}`)
	default:
		reply(t, resp, `{"name":"github.com/acme/mono","version":"1.0.0"}`)
	}
}

func (h *allHub) list() {
	if h.lists != "" {
		h.released[siblingName] = h.lists
	}
}

func indexRow(name, sum string) string {
	return `{"name":"` + name + `","vers":"1.0.0","sha256":"` + sum + `","index":1}` + "\n"
}

func allRepo(t *testing.T, fake *allHub) {
	t.Helper()
	keyring.MockInit()

	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		fake.serve(t, resp, req)
	}))
	t.Cleanup(srv.Close)

	t.Setenv("GITHUB_ACTIONS", "")
	t.Setenv("GITLAB_CI", "")
	t.Setenv("RTLY_HUB", srv.URL)
	t.Setenv("RTLY_FILES", srv.URL)
	t.Setenv(ownerkey.EnvKey, filepath.Join(t.TempDir(), "none"))

	err := keep.Default(srv.URL).Save(keep.Entry{Pass: "p1", Login: "al"})
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	t.Chdir(dir)

	bin := t.TempDir()
	fakePrograms(t, bin)
	t.Setenv("PATH", bin+string(filepath.ListSeparator)+os.Getenv("PATH"))

	// What init writes depends on the hub's answers, so each kind of hub has its own copy.
	kind := fmt.Sprint(*fake)
	if made, ok := madeRepos[kind]; ok {
		copyTree(t, made, dir)

		return
	}

	inRepo(t, "init", "-q")
	inRepo(t, "remote", "add", "origin", "https://github.com/acme/mono.git")

	// app sorts first by folder and needs zbase.
	for name, dep := range map[string]string{appDir: base, loneDir: "", base: ""} {
		module := "module(name = \"" + name + "\")\n"
		if dep != "" {
			module += "bazel_dep(name = \"" + dep + "\")\n"
		}

		put(t, filepath.Join(name, moduleFile), module)
		put(t, filepath.Join(name, "README.md"), "A library.\n")
		mustRun(
			t,
			cmdInit,
			"--name",
			"github.com/acme/"+name,
			"--version",
			ver100,
			"--license",
			"MIT",
			name,
		)
	}

	keepRepo(t, dir, kind)
}

func keepRepo(t *testing.T, dir, kind string) {
	t.Helper()

	made := filepath.Join(runDir, fmt.Sprintf("repo-%d", len(madeRepos)))
	copyTree(t, dir, made)
	madeRepos[kind] = made
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()

	err := os.CopyFS(to, os.DirFS(from))
	if err != nil {
		t.Fatal(err)
	}
}

// publishAsLinux runs publish on any system as the one that can publish.
func publishAsLinux(
	ctx context.Context, stdin io.Reader, out, errOut io.Writer, args ...string,
) int {
	deps := testEnv(errOut)
	deps.stdin, deps.stdout, deps.canPublish = stdin, out, true
	deps.client = &hub.Client{Base: os.Getenv("RTLY_HUB"), HTTP: http.DefaultClient}

	err := publishCmd(ctx, deps, args)
	if err != nil {
		say.Printf(errOut, "%s", err)
	}

	return exitCode(err, exitRefused)
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func publishHere(t *testing.T, args ...string) (int, string) {
	t.Helper()

	var buf bytes.Buffer

	code := publishAsLinux(t.Context(), strings.NewReader(""), &buf, &buf, args...)

	return code, buf.String()
}

func said(t *testing.T, out string, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Error("missing:", want, "\n", out)
		}
	}
}

func TestPublishAllSkipsWhatNeedsAFailedPackage(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := &allHub{
		sent: 0, refused: 1, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	}
	allRepo(t, fake)

	code, out := publishHere(t, flagAll, flagYes)
	if code == exitOK || fake.sent != 2 {
		t.Fatal(code, fake.sent, out)
	}

	said(t, out, "github.com/acme/zbase 1.0.0: failed",
		allApp+" 1.0.0: skipped, needs github.com/acme/zbase",
		"github.com/acme/lone 1.0.0: published")
}

func TestPublishAllAsksOnceAndDryRunShowsTheOrder(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	}
	allRepo(t, fake)

	code, out := publishHere(t, flagAll)
	if code == exitOK || strings.Count(out, "[y/N]") != 1 ||
		!strings.Contains(out, "these 3 packages") {
		t.Fatal(code, out)
	}

	code, out, errText := runCLI(t, cmdPublish, flagAll, flagDryRun, flagJSON)
	base, app := strings.Index(out, "acme/zbase"), strings.Index(out, "\""+allApp+"\"")

	if code != exitOK || base < 0 || app < base || fake.sent != 0 {
		t.Fatal(code, fake.sent, out, errText)
	}
}

func TestPublishAllHelpSaysWhatAllDoes(t *testing.T) {
	t.Parallel()

	_, out, _ := runCLI(t, cmdHelp, cmdPublish)
	said(t, out, "publish every package of the repository")

	if strings.Contains(out, "delete settings") {
		t.Fatal(out)
	}
}

type onRead struct {
	do   func()
	from io.Reader
}

func (r *onRead) Read(into []byte) (int, error) {
	r.do()

	return r.from.Read(into) //nolint:wrapcheck // the reader's own end
}

func TestPublishAllUploadsOnlyWhatItListed(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	}
	allRepo(t, fake)

	late := &onRead{
		do:   func() { put(t, filepath.Join("lone", "secret.env"), "TOKEN=1\n") },
		from: strings.NewReader("y\n"),
	}

	var buf bytes.Buffer

	code := publishAsLinux(t.Context(), late, &buf, &buf, flagAll)
	if code == exitOK || fake.sent != 2 {
		t.Fatal(code, fake.sent, buf.String())
	}

	said(
		t,
		buf.String(),
		"files changed after they were listed",
		"github.com/acme/lone 1.0.0: failed",
	)
}

const (
	appDir  = "app"
	loneDir = "lone"
)

func takeFromFolder(t *testing.T, module string) {
	t.Helper()

	put(t, filepath.Join(appDir, moduleFile), "module(name = \"app\")\n"+
		"bazel_dep(name = \""+module+"\")\n"+
		"local_path_override(module_name = \""+module+"\", path = \"../"+base+"\")\n")
	put(t, filepath.Join(appDir, "BUILD.bazel"),
		"filegroup(name = \"g\", srcs = [\"@"+module+"//:f\"])\n")
}

func appManifest(t *testing.T) string {
	t.Helper()

	raw, err := os.ReadFile(filepath.Join(appDir, "rattlery.json"))
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

func TestPublishAllStatesASiblingTakenFromAFolder(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	}
	allRepo(t, fake)
	takeFromFolder(t, base)

	stated := "github.com/acme/" + base
	before := appManifest(t)

	for _, args := range [][]string{{flagAll, "--dry-run"}, {flagAll}} {
		_, out := publishHere(t, args...)
		if strings.Contains(out, "from a folder") || appManifest(t) != before || fake.sent != 0 {
			t.Fatal(args, fake.sent, out, appManifest(t))
		}
	}

	code, out := publishHere(t, flagAll, flagYes)
	if code != exitOK || !strings.Contains(appManifest(t), stated) {
		t.Fatal(code, out, appManifest(t))
	}
}

func TestPublishAllWarnsOfASiblingItCannotState(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	}
	allRepo(t, fake)
	// Users would get no repository of this name.
	takeFromFolder(t, "other")

	_, out := publishHere(t, flagAll)
	warned := "Warning: " + allApp + ": MODULE.bazel takes other from a folder"
	said(t, out, warned, "run rtly add github.com/acme/"+base+" here")

	if strings.Index(out, warned) > strings.Index(out, "[y/N]") || fake.sent != 0 {
		t.Fatal(fake.sent, out)
	}
}

func TestPublishAllWarnsBeforeItAsks(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	}
	allRepo(t, fake)
	put(t, filepath.Join("lone", moduleFile), "module(name = \"lone\", version = \"2.0.0\")\n")

	_, out := publishHere(t, flagAll)

	warned, asked := strings.Index(out, "Warning: "), strings.Index(out, "[y/N]")
	if warned < 0 || asked < warned {
		t.Fatal(out)
	}
}

func TestPublishAllDryRunJudgesAsTheRunDoes(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := &allHub{sent: 0, refused: 0, unlogged: 0, down: "", released: map[string]string{
		"github.com/acme/zbase": indexRow("github.com/acme/zbase", strings.Repeat("a", 64)),
	}, status: 0, lists: ""}
	allRepo(t, fake)
	put(t, filepath.Join("lone", pack.ManifestFile), `{"name":"github.com/acme/lone"}`)

	code, dry := publishHere(t, flagAll, flagDryRun)
	if code != exitRefused {
		t.Fatal(code, dry)
	}

	said(t, dry, "(zbase): cannot publish", "(lone): cannot publish",
		"already published with other files")

	_, asked := publishHere(t, flagAll)
	said(t, asked, "Publish these 1 package? [y/N]")

	code, out := publishHere(t, flagAll, flagYes)
	if code != exitRefused || fake.sent != 1 {
		t.Fatal(code, fake.sent, out)
	}

	said(t, out, "github.com/acme/zbase 1.0.0: cannot publish",
		"github.com/acme/lone: cannot publish", allApp+" 1.0.0: published")
}

func TestPublishAllRefusesTwoFoldersWithOneName(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	}
	allRepo(t, fake)

	for _, file := range []string{moduleFile, pack.ManifestFile} {
		put(t, filepath.Join("examples", "old", file), readText(t, filepath.Join("lone", file)))
	}

	code, out := publishHere(t, flagAll, flagYes)
	if code == exitOK || fake.sent != 0 {
		t.Fatal(code, fake.sent, out)
	}

	said(t, out, "examples/old and lone are both github.com/acme/lone")
}

func TestPublishAllStopsAtAFailedLogCheck(t *testing.T) { //nolint:paralleltest // t.Chdir
	for _, refused := range []int{0, 1} { //nolint:paralleltest // t.Chdir
		t.Run("", func(t *testing.T) {
			fake := &allHub{
				sent:     0,
				refused:  refused,
				unlogged: refused + 1,
				down:     "",
				released: nil,
				status:   0,
				lists:    "",
			}
			allRepo(t, fake)

			code, out := publishHere(t, flagAll, flagYes)
			if code != exitVerify || fake.sent != refused+1 {
				t.Fatal(code, fake.sent, out)
			}

			said(t, out, "published, but the log check failed", "not tried")
		})
	}
}

type cancelOn struct {
	cancel func()
	word   string
	kept   bytes.Buffer
}

func (c *cancelOn) Write(data []byte) (int, error) {
	if strings.Contains(string(data), c.word) {
		c.cancel()
	}

	return c.kept.Write(data) //nolint:wrapcheck // a buffer
}

func TestPublishAllStopsBetweenPackagesOnCtrlC(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	}
	allRepo(t, fake)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	out := &cancelOn{kept: bytes.Buffer{}, word: "Published ", cancel: cancel}

	var errs bytes.Buffer

	code := publishAsLinux(ctx, strings.NewReader(""), out, &errs, flagAll, flagYes)
	if code == exitOK || fake.sent != 1 || strings.Count(out.kept.String(), "not tried") != 2 {
		t.Fatal(code, fake.sent, out.kept.String(), errs.String())
	}
}

func TestPublishAllSkipsAPublishedVersion(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := &allHub{
		sent:     0,
		refused:  0,
		unlogged: 0,
		down:     "",
		released: map[string]string{},
		status:   0,
		lists:    "",
	}
	allRepo(t, fake)

	for _, name := range []string{"app", "lone", base} {
		packed, err := pack.Pack(name)
		if err != nil {
			t.Fatal(err)
		}

		sum, _, err := ownerkey.ArchiveSum(packed.Archive)
		if err != nil {
			t.Fatal(err)
		}

		fake.released["github.com/acme/"+name] = indexRow("github.com/acme/"+name, sum)
	}

	code, out := publishHere(t, flagAll)
	if code != exitOK || fake.sent != 0 || strings.Contains(out, "[y/N]") {
		t.Fatal(code, fake.sent, out)
	}

	said(t, out, allApp+" 1.0.0: already published")
}

func TestPublishAllConfirmNamesEveryUpload(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "",
	}
	allRepo(t, fake)

	code, out := publishHere(t, flagAll, flagYes, flagConfirm, allApp+"@"+ver100)
	if code == exitOK || fake.sent != 0 {
		t.Fatal(code, fake.sent, out)
	}

	all := "github.com/acme/zbase@1.0.0,github.com/acme/lone@1.0.0," + allApp + "@1.0.0"

	code, out = publishHere(t, flagAll, flagYes, flagConfirm, all)
	if code != exitOK || fake.sent != 3 {
		t.Fatal(code, fake.sent, out)
	}
}

func TestPublishAllEndsAtTheHourlyLimit(t *testing.T) { //nolint:paralleltest // t.Chdir
	fake := &allHub{
		sent: 0, refused: 0, unlogged: 0, down: "", released: nil,
		status: 0, lists: "", limited: 2,
	}
	allRepo(t, fake)

	code, out := publishHere(t, flagAll, flagYes)
	if code != exitNetwork || fake.sent != 2 {
		t.Fatal(code, fake.sent, out)
	}

	said(t, out, "stopped at the hub's limit with 2 packages left to publish",
		"a rerun carries on where it stopped")
}

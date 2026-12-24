package toolchain_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	rattleBody = "rattle binary"
	anttBody   = "antt binary"
	version    = "0.1.0"
	bigBytes   = 180 << 20
	modelBody  = "model"
)

func sum(data string) string {
	digest := sha256.Sum256([]byte(data))

	return hex.EncodeToString(digest[:])
}

func file(body string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(body), Mode: 0o755, ModTime: time.Time{}, Sys: nil}
}

func makeArchive(t *testing.T, anttHash string, extra map[string]string, without ...string) []byte {
	t.Helper()

	info, err := json.Marshal(map[string]any{
		"commit":          "c0ffee",
		"tree":            "t",
		"source":          "https://example.org/rattle",
		"platform":        toolchain.Platform,
		"cpu":             "avx2",
		"antt":            "sha256:" + anttHash,
		"rattle":          "sha256:" + sum(rattleBody),
		"sourceDateEpoch": 1,
	})
	if err != nil {
		t.Fatal(err)
	}

	files := fstest.MapFS{
		"toolchain.json":          file(string(info)),
		"bin/rattle":              file(rattleBody),
		"bin/antt":                file(anttBody),
		"src/rattle/MODULE.bazel": file("module"),
		"rattlery.json":           file("{}"),
	}
	for name, body := range extra {
		files[name] = file(body)
	}

	for _, name := range without {
		delete(files, name)
	}

	var buf bytes.Buffer

	err = archive.Write(&buf, files)
	if err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func serve(t *testing.T, data []byte) *fetchtest.Hub {
	t.Helper()

	return fetchtest.New(t, "rattlery", "rattle-toolchain", map[string][]byte{version: data})
}

func options(t *testing.T, hub *fetchtest.Hub) (toolchain.Options, *bytes.Buffer) {
	t.Helper()

	cpu := filepath.Join(t.TempDir(), "cpuinfo")

	err := os.WriteFile(cpu, []byte("processor : 0\nflags : fpu avx avx2 sse4_2\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	client := hub.Client()
	client.CacheDir = filepath.Join(t.TempDir(), "cache")

	var out bytes.Buffer

	return toolchain.Options{
		Hub:     client,
		Out:     &out,
		Dir:     t.TempDir(),
		Root:    filepath.Join(t.TempDir(), "rattle"),
		Pin:     "",
		Cpuinfo: cpu,
		GOOS:    "linux",
		GOARCH:  "amd64",
		JSON:    false,

		Search:        "",
		NeedsOverride: true,
		OverridePath:  "",
		Progress:      nil,
		Workspace:     "",
	}, &out
}

func slotOf(opts *toolchain.Options) string {
	return filepath.Join(opts.Root, "toolchains", sum(anttBody)[:16])
}

func installedNothing(t *testing.T, opts *toolchain.Options) {
	t.Helper()

	_, err := os.Stat(slotOf(opts))
	if err == nil {
		t.Fatal("a toolchain was installed")
	}
}

func workspaceOf(opts *toolchain.Options, archiveSum string) string {
	return filepath.Join(opts.Root, "workspaces", archiveSum[:16])
}

func checkWorkspace(t *testing.T, dir string) {
	t.Helper()

	for name, want := range map[string]string{
		"rattle/MODULE.bazel": "module",
		"rattle/build/rattle": rattleBody,
		"x86-model/model":     modelBody,
	} {
		got, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // a test path
		if err != nil || string(got) != want {
			t.Fatalf("%s: %q %v", name, got, err)
		}
	}

	info, err := os.Lstat(filepath.Join(dir, "rattle", "build", "rattle"))
	if err != nil || !info.Mode().IsRegular() ||
		runtime.GOOS != "windows" && info.Mode()&0o100 == 0 {
		t.Fatalf("build/rattle is not an executable copy: %v", err)
	}
}

func checkMarker(t *testing.T, slot, archiveSum string) {
	t.Helper()

	marker, err := os.ReadFile(filepath.Join(slot, ".package")) //nolint:gosec // a test path
	if err != nil {
		t.Fatal(err)
	}

	var got toolchain.Marker

	err = json.Unmarshal(marker, &got)
	if err != nil || got.Name != toolchain.Package || got.Version != version ||
		got.SHA256 != "sha256:"+archiveSum {
		t.Fatalf("marker %s %v", marker, err)
	}
}

func TestInstallUnpacksLinksAndPrintsThePathLine(t *testing.T) {
	t.Parallel()

	hub := serve(
		t,
		makeArchive(t, sum(anttBody), map[string]string{"src/x86-model/model": modelBody}),
	)
	opts, out := options(t, hub)

	err := toolchain.Install(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}

	slot := slotOf(&opts)
	space := workspaceOf(&opts, hub.Sum)

	checkWorkspace(t, space)

	_, err = os.Stat(filepath.Join(slot, "src", "rattle", "build"))
	if err == nil {
		t.Fatal("the checked slot was written to")
	}

	for _, tool := range []string{"rattle", "antt"} {
		got, readErr := os.Readlink(filepath.Join(opts.Root, "bin", tool))
		if readErr != nil || got != filepath.Join(slot, "bin", tool) {
			t.Fatalf("bin/%s: %q %v", tool, got, readErr)
		}
	}

	checkMarker(t, slot, hub.Sum)

	linked, err := toolchain.Workspace(opts.Root)
	if err != nil || linked != filepath.Join(space, "rattle") {
		t.Fatalf("Workspace: %q %v", linked, err)
	}

	for _, want := range []string{
		"export PATH=\"" + filepath.Join(opts.Root, "bin") + ":$PATH\"",
		`local_path_override(module_name = "rattle", path = "` + filepath.Join(space, "rattle") + `")`,
		"Toolchain " + version + " installed",
		"rtly publish does not need it",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("no %q in %q", want, out.String())
		}
	}
}

func TestInstallLeavesOutLinesNobodyNeeds(t *testing.T) {
	t.Parallel()

	opts, out := options(t, serve(t, makeArchive(t, sum(anttBody), nil)))
	opts.Search, opts.NeedsOverride = filepath.Join(opts.Root, "bin"), false

	err := toolchain.Install(context.Background(), &opts)
	if err != nil || strings.Contains(out.String(), "PATH") ||
		strings.Contains(out.String(), "local_path_override") {
		t.Fatalf("%q %v", out.String(), err)
	}
}

func TestInstallWithoutAWorkspacePrintsNoBazelLine(t *testing.T) {
	t.Parallel()

	opts, out := options(t, serve(t, makeArchive(t, sum(anttBody), nil, "src/rattle/MODULE.bazel")))

	err := toolchain.Install(context.Background(), &opts)
	if err != nil || strings.Contains(out.String(), "local_path_override") {
		t.Fatalf("%q %v", out.String(), err)
	}

	_, err = os.Stat(filepath.Join(opts.Root, "workspaces"))
	if err == nil {
		t.Fatal("a workspace was made")
	}
}

func TestInstallReusesAFinishedWorkspaceAndRemakesAMissingOne(t *testing.T) {
	t.Parallel()

	hub := serve(
		t,
		makeArchive(t, sum(anttBody), map[string]string{"src/x86-model/model": modelBody}),
	)
	opts, out := options(t, hub)

	var space string

	install := func() string {
		out.Reset()

		err := toolchain.Install(context.Background(), &opts)
		if err != nil {
			t.Fatal(err)
		}

		space = workspaceOf(&opts, hub.Sum)

		_, line, _ := strings.Cut(out.String(), "local_path_override")

		return line
	}

	first := install()
	kept := filepath.Join(space, "kept")

	err := os.WriteFile(kept, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	second := install()

	_, err = os.Stat(kept)
	if err != nil || first == "" || second != first {
		t.Fatalf("not reused: %q then %q, %v", first, second, err)
	}

	err = os.RemoveAll(space)
	if err != nil {
		t.Fatal(err)
	}

	install()
	checkWorkspace(t, space)
}

func TestInstallMovesTheWorkspaceWhenTheProgramsStayTheSame(t *testing.T) {
	t.Parallel()

	opts, _ := options(t, serve(t, makeArchive(t, sum(anttBody), nil)))

	err := toolchain.Install(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}

	hub := serve(t, makeArchive(t, sum(anttBody), map[string]string{"src/rattle/compiler": "c"}))
	next, out := options(t, hub)
	next.Root = opts.Root

	err = toolchain.Install(context.Background(), &next)
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(out.String(), "already installed") {
		t.Errorf("a new package shows as %q", out.String())
	}

	checkMarker(t, slotOf(&next), hub.Sum)

	linked, err := toolchain.Workspace(next.Root)
	if err != nil || linked != filepath.Join(workspaceOf(&next, hub.Sum), "rattle") {
		t.Fatalf("Workspace: %q %v", linked, err)
	}
}

func TestInstallPrintsJSON(t *testing.T) {
	t.Parallel()

	opts, out := options(t, serve(t, makeArchive(t, sum(anttBody), nil)))
	opts.JSON = true

	err := toolchain.Install(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}

	var got struct {
		Status  string `json:"status"`
		Version string `json:"version"`
		Dir     string `json:"dir"`
	}

	err = json.Unmarshal(out.Bytes(), &got)
	if err != nil || got.Status != "installed" || got.Version != version ||
		got.Dir != slotOf(&opts) {
		t.Fatalf("%q %v", out.String(), err)
	}
}

func TestInstallKeepsItsStateInTheGivenFolder(t *testing.T) {
	t.Parallel()

	opts, _ := options(t, serve(t, makeArchive(t, sum(anttBody), nil)))
	opts.Dir = opts.Root

	err := toolchain.Install(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}

	_, err = os.Stat(filepath.Join(opts.Root, ".rtly", "checkpoint"))
	if err != nil {
		t.Fatal(err)
	}

	_, err = os.Stat(filepath.Join(".", ".rtly"))
	if err == nil {
		t.Fatal("state was written to the current folder")
	}
}

func TestInstallTwiceDownloadsOnce(t *testing.T) {
	t.Parallel()

	hub := serve(t, makeArchive(t, sum(anttBody), nil))
	opts, out := options(t, hub)

	for range 2 {
		err := toolchain.Install(context.Background(), &opts)
		if err != nil {
			t.Fatal(err)
		}
	}

	if !strings.Contains(out.String(), "already installed") || hub.ArchiveHits.Load() != 1 {
		t.Fatalf("hits %d, second run: %q", hub.ArchiveHits.Load(), out.String())
	}
}

func TestInstallTakesAnArchiveOverTheOrdinaryCap(t *testing.T) {
	t.Parallel()

	blob := make([]byte, bigBytes)

	_, err := rand.Read(blob)
	if err != nil {
		t.Fatal(err)
	}

	opts, _ := options(
		t,
		serve(t, makeArchive(t, sum(anttBody), map[string]string{"src/blob": string(blob)})),
	)

	err = toolchain.Install(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}
}

func TestInstallRefusesAVersionThatIsNotThePin(t *testing.T) {
	t.Parallel()

	opts, _ := options(t, serve(t, makeArchive(t, sum(anttBody), nil)))
	opts.Pin = "0.2.0"

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrRefused) {
		t.Fatalf("got %v", err)
	}

	installedNothing(t, &opts)

	opts.Pin = version

	err = toolchain.Install(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}
}

func TestInstallRefusesAPinThatIsACommit(t *testing.T) {
	t.Parallel()

	opts, _ := options(t, serve(t, makeArchive(t, sum(anttBody), nil)))
	opts.Pin = "3237c1496bb7"

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrUsage) {
		t.Fatalf("got %v", err)
	}
}

func TestInstallRefusesATamperedArchive(t *testing.T) {
	t.Parallel()

	hub := serve(t, makeArchive(t, sum(anttBody), nil))
	hub.Mutate = func(path string, body []byte) []byte {
		if strings.Contains(path, "/archive/") || strings.Contains(path, "/a/") {
			return append(bytes.Clone(body), 0)
		}

		return body
	}

	opts, _ := options(t, hub)

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrVerify) {
		t.Fatalf("got %v", err)
	}

	installedNothing(t, &opts)
}

func TestInstallRefusesABinaryThatIsNotTheListedOne(t *testing.T) {
	t.Parallel()

	opts, _ := options(t, serve(t, makeArchive(t, sum("another antt"), nil)))

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrVerify) {
		t.Fatalf("got %v", err)
	}

	installedNothing(t, &opts)
}

func TestInstallRefusesAYankedVersion(t *testing.T) {
	t.Parallel()

	hub := serve(t, makeArchive(t, sum(anttBody), nil))
	hub.Mutate = func(path string, body []byte) []byte {
		if strings.Contains(path, "/index/") {
			return bytes.ReplaceAll(body, []byte(`"yanked":false`), []byte(`"yanked":true`))
		}

		return body
	}

	opts, _ := options(t, hub)
	opts.Pin = version

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrRefused) || !strings.Contains(err.Error(), "yanked") {
		t.Fatalf("got %v", err)
	}

	installedNothing(t, &opts)
}

func TestMinTierDoesNotHoldTheToolchain(t *testing.T) {
	t.Parallel()

	opts, _ := options(t, serve(t, makeArchive(t, sum(anttBody), nil)))

	var warned bytes.Buffer

	opts.Hub.Warnings = &warned

	err := os.WriteFile(
		filepath.Join(opts.Dir, "rtly.toml"),
		[]byte("min_tier = \"re-checked\"\n"),
		0o600,
	)
	if err != nil {
		t.Fatal(err)
	}

	err = toolchain.Install(context.Background(), &opts)
	if err != nil || strings.Count(warned.String(), "min_tier covers dependencies") != 1 {
		t.Fatal(err, warned.String())
	}
}

func TestInstallRefusesOtherMachinesBeforeAnyDownload(t *testing.T) {
	t.Parallel()

	hub := serve(t, makeArchive(t, sum(anttBody), nil))
	opts, _ := options(t, hub)
	opts.GOOS = "windows"

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrUnsupported) {
		t.Fatalf("got %v", err)
	}

	opts.GOOS = "linux"

	err = os.WriteFile(opts.Cpuinfo, []byte("flags : fpu sse4_2\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrUnsupported) || hub.ArchiveHits.Load() != 0 {
		t.Fatalf("no AVX2: got %v, %d downloads", err, hub.ArchiveHits.Load())
	}
}

func TestInstallSeparatesAMissingPackageFromAServerFault(t *testing.T) {
	t.Parallel()

	wants := map[int]error{
		http.StatusNotFound:   toolchain.ErrRefused,
		http.StatusBadGateway: toolchain.ErrNetwork,
	}

	for status, want := range wants {
		server := httptest.NewServer(
			http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) },
			),
		)
		t.Cleanup(server.Close)

		opts, _ := options(t, fetchtest.New(t, "a", "b", nil))
		opts.Hub.HubURL = server.URL
		opts.Hub.FilesURL = server.URL

		err := toolchain.Install(context.Background(), &opts)
		if !errors.Is(err, want) {
			t.Fatalf("%d: got %v", status, err)
		}
	}
}

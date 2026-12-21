package toolchain_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	rattleBody = "rattle binary"
	anttBody   = "antt binary"
	bundleName = "rattle-toolchain-0123456789ab-x86_64-linux"
)

const version = "c0ffee"

type entry struct {
	name, body, link string
	typeflag         byte
}

func sum(data []byte) string {
	digest := sha256.Sum256(data)

	return hex.EncodeToString(digest[:])
}

func makeBundle(t *testing.T, entries []entry) []byte {
	t.Helper()

	var raw bytes.Buffer

	writer := tar.NewWriter(&raw)

	for _, item := range entries {
		head := new(tar.Header)
		head.Name = item.name
		head.Typeflag = item.typeflag
		head.Mode = 0o755
		head.Size = int64(len(item.body))
		head.Linkname = item.link

		if item.typeflag == tar.TypeDir || item.typeflag == tar.TypeSymlink {
			head.Size = 0
		}

		err := writer.WriteHeader(head)
		if err != nil {
			t.Fatal(err)
		}

		_, err = writer.Write([]byte(item.body))
		if err != nil {
			t.Fatal(err)
		}
	}

	err := writer.Close()
	if err != nil {
		t.Fatal(err)
	}

	var packed bytes.Buffer

	enc, err := zstd.NewWriter(&packed)
	if err != nil {
		t.Fatal(err)
	}

	_, err = enc.Write(raw.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	err = enc.Close()
	if err != nil {
		t.Fatal(err)
	}

	return packed.Bytes()
}

func goodEntries() []entry {
	return []entry{
		{name: bundleName, body: "", link: "", typeflag: tar.TypeDir},
		{name: bundleName + "/bin", body: "", link: "", typeflag: tar.TypeDir},
		{name: bundleName + "/bin/rattle", body: rattleBody, link: "", typeflag: tar.TypeReg},
		{name: bundleName + "/bin/antt", body: anttBody, link: "", typeflag: tar.TypeReg},
		{name: bundleName + "/model.lock", body: "lock", link: "", typeflag: tar.TypeReg},
	}
}

type release struct {
	bundle   []byte
	manifest []byte
	sums     []byte
}

func makeRelease(t *testing.T, bundle []byte) release {
	t.Helper()

	manifest, err := json.Marshal(toolchain.Manifest{
		Name:         bundleName,
		Source:       "https://example.org/rattle",
		Commit:       version,
		Tree:         "t",
		Platform:     toolchain.Platform,
		RattleSHA256: sum([]byte(rattleBody)),
		AnttSHA256:   sum([]byte(anttBody)),
		BundleSHA256: sum(bundle),
		BundleBytes:  int64(len(bundle)),
		Epoch:        1,
	})
	if err != nil {
		t.Fatal(err)
	}

	sums := sum(bundle) + "  " + bundleName + ".tar.zst\n" + sum(manifest) + "  manifest.json\n"

	return release{bundle: bundle, manifest: manifest, sums: []byte(sums)}
}

func serve(t *testing.T, rel release) *fetchtest.Hub {
	t.Helper()

	hub := fetchtest.New(t, "a", "b", nil)
	hub.AddRelease(t, toolchain.ReleaseName, version, rel.sums, map[string][]byte{
		"manifest.json":         rel.manifest,
		bundleName + ".tar.zst": rel.bundle,
	})

	return hub
}

func options(t *testing.T, hub *fetchtest.Hub) (toolchain.Options, *bytes.Buffer) {
	t.Helper()

	cpu := filepath.Join(t.TempDir(), "cpuinfo")

	err := os.WriteFile(cpu, []byte("processor : 0\nflags : fpu avx avx2 sse4_2\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer

	return toolchain.Options{
		HTTP:     nil,
		Hub:      hub.Client(),
		Out:      &out,
		Progress: nil,
		Root:     filepath.Join(t.TempDir(), "rattle"),
		Pin:      "",
		Cpuinfo:  cpu,
		GOOS:     "linux",
		GOARCH:   "amd64",
		JSON:     false,
	}, &out
}

func installedNothing(t *testing.T, root string) {
	t.Helper()

	_, err := os.Stat(filepath.Join(root, "toolchains", sum([]byte(rattleBody))[:16]))
	if err == nil {
		t.Fatal("a toolchain was installed")
	}
}

func TestInstallUnpacksLinksAndPrintsThePathLine(t *testing.T) {
	t.Parallel()

	hub := serve(t, makeRelease(t, makeBundle(t, goodEntries())))
	opts, out := options(t, hub)

	err := toolchain.Install(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}

	slot := filepath.Join(opts.Root, "toolchains", sum([]byte(rattleBody))[:16], "bin")

	for _, tool := range []string{"rattle", "antt"} {
		got, readErr := os.Readlink(filepath.Join(opts.Root, "bin", tool))
		if readErr != nil || got != filepath.Join(slot, tool) {
			t.Fatalf("bin/%s: %q %v", tool, got, readErr)
		}

		_, statErr := os.Stat(got)
		if statErr != nil {
			t.Fatal(statErr)
		}
	}

	want := "export PATH=\"" + filepath.Join(opts.Root, "bin") + ":$PATH\""
	if !strings.Contains(out.String(), want) {
		t.Fatalf("no PATH line in %q", out.String())
	}

	override := filepath.Join(
		opts.Root,
		"toolchains",
		sum([]byte(rattleBody))[:16],
		"src",
		"rattle",
	)
	if !strings.Contains(
		out.String(),
		`local_path_override(module_name = "rattle", path = "`+override+`")`,
	) {
		t.Fatalf("no Bazel line in %q", out.String())
	}
}

func TestInstallTakesARevisionOfTheCommit(t *testing.T) {
	t.Parallel()

	rel := makeRelease(t, makeBundle(t, goodEntries()))
	hub := fetchtest.New(t, "a", "b", nil)
	hub.AddRelease(t, toolchain.ReleaseName, version+"-2", rel.sums, map[string][]byte{
		"manifest.json":         rel.manifest,
		bundleName + ".tar.zst": rel.bundle,
	})

	opts, _ := options(t, hub)

	err := toolchain.Install(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}
}

func TestInstallKeepsLinksInsideTheBundle(t *testing.T) {
	t.Parallel()

	entries := append(
		goodEntries(),
		entry{name: bundleName + "/x", body: "", link: "", typeflag: tar.TypeDir},
		entry{
			name:     bundleName + "/x/model",
			body:     "",
			link:     "../model.lock",
			typeflag: tar.TypeSymlink,
		},
	)
	opts, _ := options(t, serve(t, makeRelease(t, makeBundle(t, entries))))

	err := toolchain.Install(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}

	slots, err := filepath.Glob(filepath.Join(opts.Root, "toolchains", "*", "x", "model"))
	if err != nil || len(slots) != 1 {
		t.Fatalf("got %v, %v", slots, err)
	}

	body, err := os.ReadFile(slots[0])
	if err != nil || string(body) != "lock" {
		t.Fatalf("got %q, %v", body, err)
	}
}

func TestInstallPrintsJSON(t *testing.T) {
	t.Parallel()

	hub := serve(t, makeRelease(t, makeBundle(t, goodEntries())))
	opts, out := options(t, hub)
	opts.JSON = true

	err := toolchain.Install(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}

	var got map[string]string

	err = json.Unmarshal(out.Bytes(), &got)
	if err != nil || got["status"] != "installed" || got["version"] != version ||
		got["bin"] != filepath.Join(opts.Root, "bin") {
		t.Fatalf("got %v %v", got, err)
	}
}

func TestInstallTwiceDownloadsOnce(t *testing.T) {
	t.Parallel()

	hub := serve(t, makeRelease(t, makeBundle(t, goodEntries())))
	opts, out := options(t, hub)

	for range 2 {
		err := toolchain.Install(context.Background(), &opts)
		if err != nil {
			t.Fatal(err)
		}
	}

	if !strings.Contains(out.String(), "already installed") {
		t.Fatalf("second run: %q", out.String())
	}
}

func TestInstallRefusesAReleaseThatIsNotThePin(t *testing.T) {
	t.Parallel()

	opts, _ := options(t, serve(t, makeRelease(t, makeBundle(t, goodEntries()))))
	opts.Pin = "other"

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrRefused) {
		t.Fatalf("got %v", err)
	}

	installedNothing(t, opts.Root)

	opts.Pin = version

	err = toolchain.Install(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}
}

func TestInstallRefusesATamperedBundle(t *testing.T) {
	t.Parallel()

	rel := makeRelease(t, makeBundle(t, goodEntries()))
	rel.bundle = append([]byte{}, rel.bundle...)
	rel.bundle[len(rel.bundle)-1] ^= 0xff

	opts, _ := options(t, serve(t, rel))

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrVerify) {
		t.Fatalf("got %v", err)
	}

	installedNothing(t, opts.Root)
}

func TestInstallRefusesChecksumsThatAreNotTheLoggedOnes(t *testing.T) {
	t.Parallel()

	hub := serve(t, makeRelease(t, makeBundle(t, goodEntries())))
	hub.Mutate = func(path string, body []byte) []byte {
		if strings.HasSuffix(path, "/checksums.txt") {
			return []byte(strings.Repeat("0", 64) + "  " + bundleName + ".tar.zst\n")
		}

		return body
	}

	opts, _ := options(t, hub)

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrVerify) {
		t.Fatalf("got %v", err)
	}

	installedNothing(t, opts.Root)
}

func TestInstallRefusesAManifestThatIsNotInTheChecksums(t *testing.T) {
	t.Parallel()

	hub := serve(t, makeRelease(t, makeBundle(t, goodEntries())))
	hub.Mutate = func(path string, body []byte) []byte {
		if strings.HasSuffix(path, "/manifest.json") {
			return append([]byte{' '}, body...)
		}

		return body
	}

	opts, _ := options(t, hub)

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrVerify) {
		t.Fatalf("got %v", err)
	}
}

func TestInstallRefusesUnsafeEntries(t *testing.T) {
	t.Parallel()

	cases := map[string][]entry{
		"outside the folder": append(
			goodEntries(),
			entry{name: "../evil", body: "x", link: "", typeflag: tar.TypeReg},
		),
		"another top folder": append(
			goodEntries(),
			entry{name: "other/x", body: "x", link: "", typeflag: tar.TypeReg},
		),
		"a link outside": append(
			goodEntries(),
			entry{
				name:     bundleName + "/bin/link",
				body:     "",
				link:     "/etc/passwd",
				typeflag: tar.TypeSymlink,
			},
		),
		"a relative link outside": append(
			goodEntries(),
			entry{
				name:     bundleName + "/bin/link",
				body:     "",
				link:     "../../x",
				typeflag: tar.TypeSymlink,
			},
		),
	}

	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			opts, _ := options(t, serve(t, makeRelease(t, makeBundle(t, entries))))

			err := toolchain.Install(context.Background(), &opts)
			if !errors.Is(err, toolchain.ErrVerify) {
				t.Fatalf("got %v", err)
			}

			installedNothing(t, opts.Root)
		})
	}
}

func TestInstallRefusesABinaryThatIsNotTheManifestOne(t *testing.T) {
	t.Parallel()

	entries := goodEntries()
	entries[2].body = "another binary"

	opts, _ := options(t, serve(t, makeRelease(t, makeBundle(t, entries))))

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrVerify) {
		t.Fatalf("got %v", err)
	}

	installedNothing(t, opts.Root)
}

func TestInstallRefusesOtherMachinesBeforeAnyDownload(t *testing.T) {
	t.Parallel()

	hub := serve(t, makeRelease(t, makeBundle(t, goodEntries())))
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
	if !errors.Is(err, toolchain.ErrUnsupported) {
		t.Fatalf("no AVX2: got %v", err)
	}
}

func TestInstallSeparatesAMissingReleaseFromAServerFault(t *testing.T) {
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

		hub := fetchtest.New(t, "a", "b", nil)
		opts, _ := options(t, hub)
		opts.Hub.HubURL = server.URL

		err := toolchain.Install(context.Background(), &opts)
		if !errors.Is(err, want) {
			t.Fatalf("%d: got %v", status, err)
		}
	}
}

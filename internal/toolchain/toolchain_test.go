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
	"sync/atomic"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	rattleBody = "rattle binary"
	anttBody   = "antt binary"
	bundleName = "rattle-toolchain-0123456789ab-x86_64-linux"
)

var errRejected = errors.New("rejected")

type verifier struct{ err error }

func (v verifier) Verify(context.Context, []byte, string) error { return v.err }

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
		Commit:       "c",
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

func reply(t *testing.T, data []byte) http.HandlerFunc {
	t.Helper()

	return func(w http.ResponseWriter, _ *http.Request) {
		_, err := w.Write(data)
		if err != nil {
			t.Error(err)
		}
	}
}

func serve(t *testing.T, rel release) (string, *atomic.Int32) {
	t.Helper()

	var bundleHits atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc(
		"/latest/download/manifest.json",
		reply(t, rel.manifest),
	)
	mux.HandleFunc(
		"/latest/download/SHA256SUMS",
		reply(t, rel.sums),
	)
	mux.HandleFunc(
		"/latest/download/provenance.sigstore.json",
		reply(t, []byte("{}")),
	)
	mux.HandleFunc(
		"/latest/download/"+bundleName+".tar.zst",
		func(w http.ResponseWriter, r *http.Request) {
			bundleHits.Add(1)
			reply(t, rel.bundle)(w, r)
		},
	)

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return server.URL, &bundleHits
}

func options(
	t *testing.T,
	base string,
	verify toolchain.Verifier,
) (toolchain.Options, *bytes.Buffer) {
	t.Helper()

	cpu := filepath.Join(t.TempDir(), "cpuinfo")

	err := os.WriteFile(cpu, []byte("processor : 0\nflags : fpu avx avx2 sse4_2\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer

	return toolchain.Options{
		HTTP:     nil,
		Verifier: verify,
		Out:      &out,
		Base:     base,
		Version:  "",
		Root:     filepath.Join(t.TempDir(), "rattle"),
		Cpuinfo:  cpu,
		GOOS:     "linux",
		GOARCH:   "amd64",
	}, &out
}

func installedNothing(t *testing.T, root string) {
	t.Helper()

	_, err := os.Stat(filepath.Join(root, "toolchains", sum([]byte(rattleBody))[:16]))
	if err == nil {
		t.Fatal("a toolchain was installed")
	}
}

func TestInstallUnpacksAndPrintsThePathLine(t *testing.T) {
	t.Parallel()

	base, _ := serve(t, makeRelease(t, makeBundle(t, goodEntries())))
	opts, out := options(t, base, verifier{err: nil})

	err := toolchain.Install(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(opts.Root, "current", "bin", "rattle"))
	if err != nil || string(got) != rattleBody {
		t.Fatalf("current/bin/rattle: %q %v", got, err)
	}

	want := "export PATH=\"" + filepath.Join(opts.Root, "current", "bin") + ":$PATH\""
	if !strings.Contains(out.String(), want) {
		t.Fatalf("no PATH line in %q", out.String())
	}
}

func TestInstallTwiceDownloadsOnce(t *testing.T) {
	t.Parallel()

	base, hits := serve(t, makeRelease(t, makeBundle(t, goodEntries())))
	opts, _ := options(t, base, verifier{err: nil})

	for range 2 {
		err := toolchain.Install(context.Background(), &opts)
		if err != nil {
			t.Fatal(err)
		}
	}

	if hits.Load() != 1 {
		t.Fatalf("bundle downloaded %d times", hits.Load())
	}
}

func TestInstallRefusesATamperedBundle(t *testing.T) {
	t.Parallel()

	rel := makeRelease(t, makeBundle(t, goodEntries()))
	rel.bundle = append([]byte{}, rel.bundle...)
	rel.bundle[len(rel.bundle)-1] ^= 0xff

	base, _ := serve(t, rel)
	opts, _ := options(t, base, verifier{err: nil})

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrVerify) {
		t.Fatalf("got %v", err)
	}

	installedNothing(t, opts.Root)
}

func TestInstallRefusesWhenProvenanceFails(t *testing.T) {
	t.Parallel()

	base, _ := serve(t, makeRelease(t, makeBundle(t, goodEntries())))
	opts, _ := options(t, base, verifier{err: errRejected})

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrVerify) || !errors.Is(err, errRejected) {
		t.Fatalf("got %v", err)
	}

	installedNothing(t, opts.Root)
}

func TestInstallRefusesSumsThatDisagreeWithTheManifest(t *testing.T) {
	t.Parallel()

	rel := makeRelease(t, makeBundle(t, goodEntries()))
	rel.sums = []byte(strings.Repeat("0", 64) + "  " + bundleName + ".tar.zst\n")

	base, _ := serve(t, rel)
	opts, _ := options(t, base, verifier{err: nil})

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
		"a link": append(
			goodEntries(),
			entry{
				name:     bundleName + "/bin/link",
				body:     "",
				link:     "/etc/passwd",
				typeflag: tar.TypeSymlink,
			},
		),
	}

	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			base, _ := serve(t, makeRelease(t, makeBundle(t, entries)))
			opts, _ := options(t, base, verifier{err: nil})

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

	base, _ := serve(t, makeRelease(t, makeBundle(t, entries)))
	opts, _ := options(t, base, verifier{err: nil})

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrVerify) {
		t.Fatalf("got %v", err)
	}

	installedNothing(t, opts.Root)
}

func TestInstallRefusesOtherMachinesBeforeAnyDownload(t *testing.T) {
	t.Parallel()

	base, hits := serve(t, makeRelease(t, makeBundle(t, goodEntries())))
	opts, _ := options(t, base, verifier{err: nil})
	opts.GOOS = "windows"

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrUnsupported) || hits.Load() != 0 {
		t.Fatalf("got %v, %d downloads", err, hits.Load())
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

		opts, _ := options(t, server.URL, verifier{err: nil})

		err := toolchain.Install(context.Background(), &opts)
		if !errors.Is(err, want) {
			t.Fatalf("%d: got %v", status, err)
		}
	}
}

func TestInstallRefusesABadVersion(t *testing.T) {
	t.Parallel()

	opts, _ := options(t, "http://127.0.0.1:1", verifier{err: nil})
	opts.Version = "../1"

	err := toolchain.Install(context.Background(), &opts)
	if !errors.Is(err, toolchain.ErrUsage) {
		t.Fatalf("got %v", err)
	}
}

func TestSigstoreRefusesAnAttestationThatIsNotOne(t *testing.T) {
	t.Parallel()

	err := toolchain.Sigstore{}.Verify(context.Background(), []byte("{}"), sum([]byte("x")))
	if err == nil {
		t.Fatal("an empty attestation passed")
	}
}

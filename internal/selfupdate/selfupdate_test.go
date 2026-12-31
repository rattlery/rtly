package selfupdate_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/release"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/selfupdate"
)

const (
	archiveName = "rtly_linux_amd64.tar.gz"
	newest      = "1.2.0"
	programName = "rtly"
	intel       = "amd64"
	arm         = "arm64"
	untouched   = "old"
)

func tarball(t *testing.T, content string) []byte {
	t.Helper()

	var buf bytes.Buffer

	zipper := gzip.NewWriter(&buf)
	writer := tar.NewWriter(zipper)

	for _, name := range []string{"LICENSE", programName} {
		body := "l"
		if name == programName {
			body = content
		}

		err := writer.WriteHeader(&tar.Header{
			Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg,
			ModTime: time.Time{}, Linkname: "", Uid: 0, Gid: 0, Uname: "", Gname: "",
			AccessTime: time.Time{}, ChangeTime: time.Time{}, Devmajor: 0, Devminor: 0,
			Xattrs: nil, PAXRecords: nil, //nolint:staticcheck // exhaustruct needs every field
			Format: tar.FormatUnknown,
		})
		if err != nil {
			t.Fatal(err)
		}

		_, err = writer.Write([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
	}

	err := errors.Join(writer.Close(), zipper.Close())
	if err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func zipped(t *testing.T, name, content string) []byte {
	t.Helper()

	var buf bytes.Buffer

	writer := zip.NewWriter(&buf)

	entry, err := writer.Create(name)
	if err != nil {
		t.Fatal(err)
	}

	_, err = entry.Write([]byte(content))

	err = errors.Join(err, writer.Close())
	if err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

//nolint:ireturn // test helper
func newSigner(t *testing.T) hybrid.Signer {
	t.Helper()

	_, signer, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	return signer
}

type published struct {
	signer  hybrid.Signer
	archive []byte
	sums    []byte
	sig     []byte
}

func sign(t *testing.T, binary string) *published {
	t.Helper()

	return signVersion(t, "v"+newest, binary)
}

func signVersion(t *testing.T, version, binary string) *published {
	t.Helper()

	archive := tarball(t, binary)
	hash := sha256.Sum256(archive)
	sums := []byte(hex.EncodeToString(hash[:]) + "  " + archiveName + "\n")
	signer := newSigner(t)

	sig, err := release.Sign(signer, version, sums)
	if err != nil {
		t.Fatal(err)
	}

	return &published{signer: signer, archive: archive, sums: sums, sig: sig}
}

func serve(t *testing.T, rel *published) *httptest.Server {
	t.Helper()

	files := map[string][]byte{"checksums.txt": rel.sums, archiveName: rel.archive}
	if rel.sig != nil {
		files["checksums.txt.sig"] = rel.sig
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Location", "/tag/v"+newest)
		resp.WriteHeader(http.StatusFound)
	})
	mux.HandleFunc("/download/v"+newest+"/", func(resp http.ResponseWriter, req *http.Request) {
		data, found := files[path.Base(req.URL.Path)]
		if !found {
			http.NotFound(resp, req)

			return
		}

		_, _ = resp.Write(data) //nolint:errcheck // the test client reads it
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return srv
}

func installed(t *testing.T) string {
	t.Helper()

	target := filepath.Join(t.TempDir(), programName)

	err := os.WriteFile(target, []byte(untouched), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	return target
}

func options(
	base, target, version string, out *bytes.Buffer, keys ...hybrid.PublicKey,
) *selfupdate.Options {
	return &selfupdate.Options{
		HTTP: nil, Out: out, Progress: nil, Base: base, Version: version, Path: target,
		GOOS: "linux", GOARCH: intel, Keys: keys,
		OnDisk: nil,
	}
}

func update(t *testing.T, rel *published, key hybrid.PublicKey) (string, error) {
	t.Helper()

	target := installed(t)
	err := selfupdate.Run(
		t.Context(),
		options(serve(t, rel).URL, target, "1.1.0", new(bytes.Buffer), key),
	)

	got, readErr := os.ReadFile(target) //nolint:gosec // a temp file
	if readErr != nil {
		t.Fatal(readErr)
	}

	return string(got), err
}

func TestRunReplacesTheBinaryWhenTheReleaseKeySignedIt(t *testing.T) {
	t.Parallel()

	rel := sign(t, "new")

	got, err := update(t, rel, rel.signer.Public())
	if err != nil || got != "new" {
		t.Fatalf("%v %q", err, got)
	}
}

func TestRunRefusesAReleaseThatDoesNotVerify(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(*published){
		"signed by another key": func(rel *published) { rel.signer = newSigner(t) },
		"changed checksums":     func(rel *published) { rel.sums = sign(t, "evil").sums },
		"changed archive":       func(rel *published) { rel.archive = tarball(t, "evil") },
		"missing signature":     func(rel *published) { rel.sig = nil },
		"garbage signature":     func(rel *published) { rel.sig = []byte("junk") },
	} {
		rel := sign(t, "new")
		change(rel)

		got, err := update(t, rel, rel.signer.Public())
		if !errors.Is(err, fetch.ErrVerify) || got != untouched ||
			!strings.Contains(err.Error(), "nothing was replaced") {
			t.Errorf("%s: %v %q", name, err, got)
		}
	}
}

func TestRunRefusesAnOlderReleaseServedAsTheNewest(t *testing.T) {
	t.Parallel()

	replayed := signVersion(t, "v1.1.5", "older")

	got, err := update(t, replayed, replayed.signer.Public())
	if !errors.Is(err, fetch.ErrVerify) || got != untouched ||
		!strings.Contains(err.Error(), "nothing was replaced") {
		t.Fatalf("%v %q", err, got)
	}
}

func TestRunDoesNothingWhenAlreadyNewest(t *testing.T) {
	t.Parallel()

	srv := serve(t, sign(t, "new"))
	target := installed(t)

	var out bytes.Buffer

	err := selfupdate.Run(t.Context(), options(srv.URL, target, "1.2.0", &out))

	got, _ := os.ReadFile(target) //nolint:errcheck,gosec // a temp file, compared below
	if err != nil || string(got) != untouched || !strings.Contains(out.String(), "newest version") {
		t.Fatalf("%v %q %q", err, got, out.String())
	}
}

func TestRunRefusesWhereItCannotWrite(t *testing.T) {
	t.Parallel()

	srv := serve(t, sign(t, "new"))
	missing := filepath.Join(t.TempDir(), "gone", programName)

	err := selfupdate.Run(t.Context(), options(srv.URL, missing, "1.1.0", new(bytes.Buffer)))
	if !errors.Is(err, fetch.ErrRefused) || !strings.Contains(err.Error(), "cannot be written") {
		t.Fatalf("%v", err)
	}
}

const brewCommand = "brew upgrade rtly"

func TestRunLeavesAPackageManagersCopyAlone(t *testing.T) {
	t.Parallel()

	rel := sign(t, "new")
	srv := serve(t, rel)

	for _, item := range []struct {
		program, want string
		records       []string
	}{
		{"Cellar/rtly/1.1.0/bin", brewCommand, []string{"../INSTALL_RECEIPT.json"}},
		{"apps/rtly/1.1.0", "scoop update rtly", []string{"scoop-install.json"}},
		{"apps/rtly/1.1.0", "scoop update rtly", []string{"install.json", "manifest.json"}},
		{"lib/rtly/tools", "choco upgrade rtly", []string{"../rtly.nupkg"}},
		{"Cellar/mine/bin", "", nil},
		{"work/scoop/mine", "", nil},
		{"winget/chocolatey/snap/mine", "", []string{"manifest.json"}},
		{"WinGet/Packages/rtly", "", []string{"Rattlery.rtly_Microsoft.Winget.Source_8wekyb3d8bbwe.db"}},
	} {
		dir := filepath.Join(t.TempDir(), filepath.FromSlash(item.program))
		target := filepath.Join(dir, programName)

		err := os.MkdirAll(dir, 0o750)
		for _, name := range append([]string{programName}, item.records...) {
			err = errors.Join(err, os.WriteFile(filepath.Join(dir, name), []byte(untouched), 0o600))
		}

		if err != nil {
			t.Fatal(err)
		}

		out := new(bytes.Buffer)

		err = selfupdate.Run(
			t.Context(), options(srv.URL, target, "1.1.0", out, rel.signer.Public()),
		)
		if item.want == brewCommand {
			if !errors.Is(err, fetch.ErrRefused) || !strings.Contains(err.Error(), item.want) {
				t.Errorf("%s: %v", item.program, err)
			}

			continue
		}

		if err != nil || strings.Contains(out.String(), "Warning") != (item.want != "") ||
			!strings.Contains(out.String(), item.want) {
			t.Errorf("%s: %v %q", item.program, err, out)
		}
	}
}

func TestRunHasAReleaseForBothMacs(t *testing.T) {
	t.Parallel()

	srv := serve(t, sign(t, "new"))

	for _, arch := range []string{intel, arm} {
		opts := options(srv.URL, installed(t), newest, new(bytes.Buffer))
		opts.GOOS, opts.GOARCH = "darwin", arch

		err := selfupdate.Run(t.Context(), opts)
		if err != nil {
			t.Errorf("%s: %v", arch, err)
		}
	}
}

func TestRunOnWindowsKeepsTheProgramsArchitecture(t *testing.T) {
	t.Parallel()

	signer := newSigner(t)
	files := map[string][]byte{}

	sums := make([]byte, 0, 2*sha256.BlockSize*2)

	for _, arch := range []string{intel, arm} {
		name := "rtly_windows_" + arch + ".zip"
		files[name] = zipped(t, programName+".exe", arch)
		hash := sha256.Sum256(files[name])
		sums = append(sums, hex.EncodeToString(hash[:])+"  "+name+"\n"...)
	}

	sig, err := release.Sign(signer, "v"+newest, sums)
	if err != nil {
		t.Fatal(err)
	}

	files["checksums.txt"], files["checksums.txt.sig"] = sums, sig
	srv := httptest.NewServer(http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/latest" {
			resp.Header().Set("Location", "/tag/v"+newest)
			resp.WriteHeader(http.StatusFound)

			return
		}

		data := files[path.Base(req.URL.Path)]
		_, _ = resp.Write(data) //nolint:errcheck // the test client reads it
	}))
	t.Cleanup(srv.Close)

	for _, arch := range []string{intel, arm} {
		target := installed(t)
		opts := options(srv.URL, target, "1.1.0", new(bytes.Buffer), signer.Public())
		opts.GOOS, opts.GOARCH = "windows", arch

		err := selfupdate.Run(t.Context(), opts)
		got, readErr := os.ReadFile(target) //nolint:gosec // a temp file

		if err != nil || readErr != nil || string(got) != arch {
			t.Errorf("%s: %v %v %q", arch, err, readErr, got)
		}
	}
}

func TestUpdateCommandKnowsTheNixStore(t *testing.T) {
	t.Parallel()

	got := selfupdate.UpdateCommand("/nix/store/0000-rtly-1.1.0/bin/rtly")
	if got != "nix profile upgrade rtly" {
		t.Fatal(got)
	}
}

func TestUpdateCommandFollowsAHomebrewLinkIntoTheCellar(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	keg := filepath.Join(root, "Cellar", "rtly", "1.1.0")
	pkg := filepath.Join(keg, "bin")
	link := filepath.Join(root, "bin", programName)
	target := filepath.Join(pkg, programName)

	err := errors.Join(
		os.MkdirAll(pkg, 0o750),
		os.MkdirAll(filepath.Dir(link), 0o750),
		os.WriteFile(target, []byte(untouched), 0o600),
		os.WriteFile(filepath.Join(keg, "INSTALL_RECEIPT.json"), nil, 0o600),
	)
	if err != nil {
		t.Fatal(err)
	}

	err = os.Symlink(target, link)
	if err != nil {
		t.Skip("no symlinks here:", err)
	}

	for program, want := range map[string]string{
		link:                                brewCommand,
		filepath.Join(t.TempDir(), "plain"): "rtly self update",
	} {
		if got := selfupdate.UpdateCommand(program); got != want {
			t.Errorf("%s: %s", program, got)
		}
	}
}

func TestRunReportsTheVersionOnDiskWhenItIsTheNewest(t *testing.T) {
	t.Parallel()

	srv := serve(t, sign(t, "new"))

	var got string

	opts := options(srv.URL, installed(t), "9.0.0", new(bytes.Buffer))
	opts.OnDisk = func(version string) { got = version }

	err := selfupdate.Run(t.Context(), opts)
	if err != nil || got != "9.0.0" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestRunReportsTheNewVersionAfterReplacing(t *testing.T) {
	t.Parallel()

	rel := sign(t, "new")

	var got string

	opts := options(
		serve(t, rel).URL,
		installed(t),
		"1.1.0",
		new(bytes.Buffer),
		rel.signer.Public(),
	)
	opts.OnDisk = func(version string) { got = version }

	err := selfupdate.Run(t.Context(), opts)
	if err != nil || got != "1.2.0" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestRunRefusesAPlainHTTPReleaseAddress(t *testing.T) {
	t.Parallel()

	err := selfupdate.Run(
		t.Context(),
		options("http://example.com/releases", installed(t), "1.0.0", new(bytes.Buffer)),
	)
	if !errors.Is(err, fetch.ErrUsage) {
		t.Fatalf("%v", err)
	}
}

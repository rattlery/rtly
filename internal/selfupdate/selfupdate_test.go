package selfupdate_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/selfupdate"
)

const (
	archiveName = "rtly_linux_amd64.tar.gz"
	newest      = "1.2.0"
)

func tarball(t *testing.T, content string) []byte {
	t.Helper()

	var buf bytes.Buffer

	zipper := gzip.NewWriter(&buf)
	writer := tar.NewWriter(zipper)

	for _, name := range []string{"LICENSE", "rtly"} {
		body := "l"
		if name == "rtly" {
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

func release(t *testing.T, binary, sumOf string) *httptest.Server {
	t.Helper()

	tag := newest

	archive := tarball(t, binary)
	hash := sha256.Sum256(tarball(t, sumOf))
	sums := hex.EncodeToString(hash[:]) + "  " + archiveName + "\n"

	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(resp http.ResponseWriter, _ *http.Request) {
		resp.Header().Set("Location", "/tag/v"+tag)
		resp.WriteHeader(http.StatusFound)
	})
	mux.HandleFunc(
		"/download/v"+tag+"/checksums.txt",
		func(resp http.ResponseWriter, _ *http.Request) {
			_, _ = resp.Write([]byte(sums)) //nolint:errcheck // the test client reads it
		},
	)
	mux.HandleFunc(
		"/download/v"+tag+"/"+archiveName,
		func(resp http.ResponseWriter, _ *http.Request) {
			_, _ = resp.Write(archive) //nolint:errcheck // the test client reads it
		},
	)

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	return srv
}

func installed(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "rtly")

	err := os.WriteFile(path, []byte("old"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	return path
}

func options(base, path, version string, out *bytes.Buffer) *selfupdate.Options {
	return &selfupdate.Options{
		HTTP: nil, Out: out, Progress: nil, Base: base, Version: version, Path: path,
		GOOS: "linux", GOARCH: "amd64",
	}
}

func TestRunReplacesTheBinaryAfterTheChecksumMatches(t *testing.T) {
	t.Parallel()

	srv := release(t, "new", "new")
	path := installed(t)

	var out bytes.Buffer

	err := selfupdate.Run(t.Context(), options(srv.URL, path, "1.1.0", &out))

	got, _ := os.ReadFile(path) //nolint:errcheck,gosec // a temp file, compared below
	if err != nil || string(got) != "new" ||
		!strings.Contains(out.String(), "Updated rtly 1.1.0 to 1.2.0") {
		t.Fatalf("%v %q %q", err, got, out.String())
	}
}

func TestRunLeavesTheBinaryWhenTheChecksumDiffers(t *testing.T) {
	t.Parallel()

	srv := release(t, "tampered", "genuine")
	path := installed(t)

	err := selfupdate.Run(t.Context(), options(srv.URL, path, "1.1.0", new(bytes.Buffer)))

	got, _ := os.ReadFile(path) //nolint:errcheck,gosec // a temp file, compared below
	if !errors.Is(err, fetch.ErrVerify) || string(got) != "old" {
		t.Fatalf("%v %q", err, got)
	}
}

func TestRunDoesNothingWhenAlreadyNewest(t *testing.T) {
	t.Parallel()

	srv := release(t, "new", "new")
	path := installed(t)

	var out bytes.Buffer

	err := selfupdate.Run(t.Context(), options(srv.URL, path, "1.2.0", &out))

	got, _ := os.ReadFile(path) //nolint:errcheck,gosec // a temp file, compared below
	if err != nil || string(got) != "old" || !strings.Contains(out.String(), "newest version") {
		t.Fatalf("%v %q %q", err, got, out.String())
	}
}

func TestRunRefusesWhereItCannotWrite(t *testing.T) {
	t.Parallel()

	srv := release(t, "new", "new")
	missing := filepath.Join(t.TempDir(), "gone", "rtly")

	err := selfupdate.Run(t.Context(), options(srv.URL, missing, "1.1.0", new(bytes.Buffer)))
	if !errors.Is(err, fetch.ErrRefused) || !strings.Contains(err.Error(), "cannot be written") {
		t.Fatalf("%v", err)
	}

	managed := filepath.Join(t.TempDir(), "Cellar", "rtly")

	err = selfupdate.Run(t.Context(), options(srv.URL, managed, "1.1.0", new(bytes.Buffer)))
	if !errors.Is(err, fetch.ErrRefused) || !strings.Contains(err.Error(), "package manager") {
		t.Fatalf("%v", err)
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

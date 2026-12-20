package fetch_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	v100     = "1.0.0"
	acmeLib  = "acme/lib"
	logEntry = "/log/entries/2"
)

func newHub(t *testing.T) *fetchtest.Hub {
	t.Helper()

	return fetchtest.New(t, "acme", "lib", map[string][]byte{v100: fetchtest.Tar(t)})
}

func TestAddInstallsAndLocks(t *testing.T) {
	t.Parallel()

	hub := newHub(t)
	dir := t.TempDir()

	pkg, err := hub.Client().Add(context.Background(), dir, acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	if pkg.Version != v100 || pkg.Name != acmeLib || pkg.Index != hub.Index {
		t.Fatalf("unexpected row %+v", pkg)
	}

	if !strings.Contains(pkg.String(), "claimed by publisher") {
		t.Fatalf("label %q", pkg.String())
	}

	checkInstalled(t, dir, hub, pkg)
}

func checkInstalled(t *testing.T, dir string, hub *fetchtest.Hub, pkg fetch.Result) {
	t.Helper()

	_, err := os.Stat(filepath.Join(dir, ".rtly", "pkgs", "acme", "lib", v100, "lib.rattle"))
	if err != nil {
		t.Fatal(err)
	}

	file, err := lock.Read(dir)
	if err != nil {
		t.Fatal(err)
	}

	row, found := file.Find(acmeLib)
	if !found || row != pkg.Package || row.SHA256 != "sha256:"+hub.Sum {
		t.Fatalf("lock row %+v", row)
	}
}

func TestAddAcceptsGzip(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer

	zipper := gzip.NewWriter(&buf)

	_, err := zipper.Write(fetchtest.Tar(t))
	if err != nil {
		t.Fatal(err)
	}

	err = zipper.Close()
	if err != nil {
		t.Fatal(err)
	}

	hub := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: buf.Bytes()})

	_, err = hub.Client().Add(context.Background(), t.TempDir(), "acme/lib@1.0.0")
	if err != nil {
		t.Fatal(err)
	}
}

func TestAddPicksNewestStable(t *testing.T) {
	t.Parallel()

	hub := fetchtest.New(t, "acme", "lib", map[string][]byte{
		"1.2.0":      fetchtest.Tar(t),
		"1.10.0":     fetchtest.TarWith(t, "module two\n"),
		"2.0.0-rc.1": fetchtest.TarWith(t, "module three\n"),
	})

	pkg, err := hub.Client().Add(context.Background(), t.TempDir(), acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	if pkg.Version != "1.10.0" {
		t.Fatalf("picked %s", pkg.Version)
	}
}

func refused(t *testing.T, mutate func(path string, body []byte) []byte, want string) {
	t.Helper()

	hub := newHub(t)
	hub.Mutate = mutate
	dir := t.TempDir()

	_, err := hub.Client().Add(context.Background(), dir, acmeLib)
	if err == nil || fetch.ExitCode(err) != fetch.ExitVerify ||
		!strings.Contains(err.Error(), want) {
		t.Fatalf("want a verify refusal containing %q, got %v", want, err)
	}

	_, err = os.Stat(filepath.Join(dir, ".rtly", "pkgs"))
	if err == nil {
		t.Fatal("something was unpacked")
	}

	_, err = os.Stat(lock.Path(dir))
	if err == nil {
		t.Fatal("a lock was written")
	}
}

func TestAddRefusesWrongHash(t *testing.T) {
	t.Parallel()

	refused(t, func(path string, body []byte) []byte {
		if strings.HasPrefix(path, "/a/") {
			return append(bytes.Clone(body), 0)
		}

		return body
	}, "sha256")
}

func TestAddRefusesBadEntrySignature(t *testing.T) {
	t.Parallel()

	refused(t, func(path string, body []byte) []byte {
		if path == logEntry {
			return bytes.Replace(body, []byte(v100), []byte("1.0.1"), 1)
		}

		return body
	}, "entry")
}

func TestAddRefusesBadProof(t *testing.T) {
	t.Parallel()

	refused(t, func(path string, body []byte) []byte {
		if strings.HasPrefix(path, "/v0/log/proof/") {
			out := bytes.Clone(body)
			out[0] = 'A' + (out[0]+1)%26

			return out
		}

		return body
	}, "proof")
}

func TestAddRefusesUnsignedCheckpoint(t *testing.T) {
	t.Parallel()

	refused(t, func(path string, body []byte) []byte {
		if path == "/log/checkpoint" {
			return bytes.Replace(body, []byte("\n3\n"), []byte("\n4\n"), 1)
		}

		return body
	}, "checkpoint")
}

func TestAddRefusesUnknownEntryField(t *testing.T) {
	t.Parallel()

	refused(t, func(path string, body []byte) []byte {
		if path == logEntry {
			return bytes.Replace(body, []byte(`"size"`), []byte(`"extra":1,"size"`), 1)
		}

		return body
	}, "entry")
}

func pinned(t *testing.T, hub *fetchtest.Hub, text string) error {
	t.Helper()

	dir := t.TempDir()

	err := os.MkdirAll(filepath.Join(dir, ".rtly"), 0o750)
	if err != nil {
		t.Fatal(err)
	}

	err = os.WriteFile(filepath.Join(dir, ".rtly", "checkpoint"), []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = hub.Client().Add(context.Background(), dir, acmeLib)
	if err != nil {
		return fmt.Errorf("add: %w", err)
	}

	return nil
}

func TestAddRefusesShrunkOrForkedLog(t *testing.T) {
	t.Parallel()

	hub := newHub(t)
	root := hub.Root(t)
	other := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

	cases := map[string]string{
		"shrunk":  fmt.Sprintf("%d\n%s\n", root.Size+5, root.Hash),
		"fork":    fmt.Sprintf("%d\n%s\n", root.Size, other),
		"rewrite": fmt.Sprintf("%d\n%s\n", root.Size-1, other),
	}

	for name, text := range cases {
		err := pinned(t, hub, text)
		if fetch.ExitCode(err) != fetch.ExitVerify {
			t.Fatalf("%s: got %v", name, err)
		}
	}
}

func TestAddAcceptsGrownLog(t *testing.T) {
	t.Parallel()

	hub := newHub(t)
	dir := t.TempDir()

	_, err := hub.Client().Add(context.Background(), dir, "acme/lib@1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	hub.Grow(t)
	hub.Grow(t)

	err = os.RemoveAll(filepath.Join(dir, ".rtly", "pkgs"))
	if err != nil {
		t.Fatal(err)
	}

	_, err = hub.Client().Add(context.Background(), dir, "acme/lib@1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	pin := filepath.Join(dir, ".rtly", "checkpoint")

	saved, err := os.ReadFile(pin) //nolint:gosec // the path is inside a test temp folder
	if err != nil || !strings.HasPrefix(string(saved), "5\n") {
		t.Fatalf("saved %q, %v", saved, err)
	}
}

func rawHeader(name string, kind byte, link string, size int64) *tar.Header {
	//nolint:exhaustruct_v5 // the other header fields stay empty
	return &tar.Header{
		Name:     name,
		Typeflag: kind,
		Linkname: link,
		Size:     size,
		Mode:     0o644,
		Format:   tar.FormatUSTAR,
	}
}

func fixChecksum(hdr []byte) {
	copy(hdr[148:156], "        ")

	sum := 0
	for _, b := range hdr {
		sum += int(b)
	}

	copy(hdr[148:156], fmt.Sprintf("%06o\x00 ", sum))
}

func buildTar(t *testing.T, headers ...*tar.Header) []byte {
	t.Helper()

	var buf bytes.Buffer

	writer := tar.NewWriter(&buf)

	for _, hdr := range headers {
		err := writer.WriteHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}

		if hdr.Size > 0 {
			_, err = writer.Write([]byte("x"))
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	err := writer.Close()
	if err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func TestAddRefusesUnsafeArchives(t *testing.T) {
	t.Parallel()

	file := func(name string) *tar.Header { return rawHeader(name, tar.TypeReg, "", 1) }

	cases := map[string][]byte{
		"symlink":  buildTar(t, rawHeader("l", tar.TypeSymlink, "/etc", 0)),
		"hardlink": buildTar(t, file("a.rattle"), rawHeader("b", tar.TypeLink, "a.rattle", 0)),
		"dup":      buildTar(t, file("a.rattle"), file("a.rattle")),
		"casefold": buildTar(t, file("a.rattle"), file("A.rattle")),
		"reserved": buildTar(t, file("con.rattle")),
		"trailing": buildTar(t, file("a.")),
		"dotdot":   buildTar(t, file("../a")),
		"absolute": buildTar(t, file("/a")),
		"nonNFC":   nonNFC(t),
	}

	for name, data := range cases {
		hub := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: data})
		dir := t.TempDir()

		_, err := hub.Client().Add(context.Background(), dir, acmeLib)
		if fetch.ExitCode(err) != fetch.ExitVerify {
			t.Errorf("%s: got %v", name, err)
		}

		_, err = os.Stat(filepath.Join(dir, ".rtly", "pkgs", "acme", "lib", v100))
		if err == nil {
			t.Errorf("%s: unpacked", name)
		}
	}
}

func nonNFC(t *testing.T) []byte {
	t.Helper()

	data := bytes.Replace(
		buildTar(t, rawHeader("cafeXY", tar.TypeReg, "", 1)),
		[]byte("cafeXY"), []byte("cafe\xcc\x81"), 1,
	)
	fixChecksum(data[:512])

	return data
}

func TestAddRefusesBadSpec(t *testing.T) {
	t.Parallel()

	_, err := fetch.Add(context.Background(), "http://x", t.TempDir(), "../etc/passwd")
	if fetch.ExitCode(err) != fetch.ExitUsage {
		t.Fatalf("got %v", err)
	}
}

func TestAddWithoutKeysIsRefused(t *testing.T) {
	t.Parallel()

	_, err := fetch.Add(context.Background(), "http://x", t.TempDir(), acmeLib)
	if fetch.ExitCode(err) != fetch.ExitVerify {
		t.Fatalf("got %v", err)
	}
}

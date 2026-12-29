package toolchain_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/toolchain"
)

type stdEntry struct {
	name, body string
	kind       byte
}

func hexSum(data []byte) string {
	sum := sha256.Sum256(data)

	return hex.EncodeToString(sum[:])
}

const compiler = "proved"

func cas(body string) stdEntry {
	sum := hexSum([]byte(body))

	return stdEntry{name: "cas/" + sum[:2] + "/" + sum, body: body, kind: tar.TypeReg}
}

func action(body string) stdEntry {
	sum := hexSum([]byte(body))

	return stdEntry{name: "ac/" + sum[:2] + "/" + sum, body: body, kind: tar.TypeReg}
}

// pb is one length-delimited protobuf field.
func pb(number uint64, value string) string {
	out := binary.AppendUvarint(nil, number<<3|2)

	return string(append(binary.AppendUvarint(out, uint64(len(value))), value...))
}

func digestOf(body string, extra int) string {
	size := uint64(len(body) + extra) //nolint:gosec // never negative

	return pb(1, hexSum([]byte(body))) + string(binary.AppendUvarint([]byte{2 << 3}, size))
}

func outputFile(name, body string) string {
	return pb(2, pb(1, "bazel-out/k8/bin/external/rattle+/"+name)+pb(2, digestOf(body, 0)))
}

func ordered(entries ...stdEntry) []stdEntry {
	slices.SortStableFunc(
		entries,
		func(a, b stdEntry) int { return strings.Compare(a.name, b.name) },
	)

	return entries
}

// goodStd is a library with one file output and one folder output.
func goodStd(extra ...stdEntry) []stdEntry {
	folder := pb(1, pb(1, pb(1, "in")+pb(2, digestOf("inside", 0))))
	entry := outputFile("rattle", compiler) +
		pb(3, pb(1, "bazel-out/k8/bin/external/rattle+/dir")+pb(3, digestOf(folder, 0)))

	// Bazel names the empty blob for the streams of an action that printed nothing.
	entry += pb(6, digestOf("", 0)) + pb(8, digestOf("", 0))

	return ordered(append(extra, action(entry), cas(compiler), cas(folder), cas("inside"))...)
}

func packStd(t *testing.T, entries ...stdEntry) ([]byte, *toolchain.StdLib) {
	t.Helper()

	var packed bytes.Buffer

	zipper, err := zstd.NewWriter(&packed)
	if err != nil {
		t.Fatal(err)
	}

	files := tar.NewWriter(zipper)
	total := int64(0)

	for _, one := range entries {
		head := &tar.Header{ //nolint:exhaustruct_v5 // the rest is zero
			Name: one.name, Typeflag: one.kind, Mode: 0o644, Format: tar.FormatUSTAR,
			ModTime: time.Unix(0, 0),
		}
		if one.kind == tar.TypeReg {
			head.Size = int64(len(one.body))
			total += head.Size
		} else {
			head.Linkname = one.body
		}

		err = files.WriteHeader(head)
		if err == nil && one.kind == tar.TypeReg {
			_, err = files.Write([]byte(one.body))
		}

		if err != nil {
			t.Fatal(err)
		}
	}

	err = errors.Join(files.Close(), zipper.Close())
	if err != nil {
		t.Fatal(err)
	}

	data := packed.Bytes()

	return data, &toolchain.StdLib{
		SHA256: "sha256:" + hexSum(data), Size: int64(len(data)), UnpackedSize: total,
		Compiler: "sha256:" + hexSum([]byte(compiler)),
	}
}

func stdFetch(
	t *testing.T, served []byte, lib *toolchain.StdLib, asked *string,
) *toolchain.StdFetch {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			*asked = req.Header.Get("Range")
			http.ServeContent(resp, req, "std", time.Time{}, bytes.NewReader(served))
		}))
	t.Cleanup(server.Close)

	return &toolchain.StdFetch{
		Log: nil,
		Hub: &fetch.Client{ //nolint:exhaustruct_v5 // only the files host
			FilesURL: server.URL, HTTP: server.Client(),
		},
		Lib:  lib,
		Dest: filepath.Join(t.TempDir(), "std", "1.0.0"),
		Out:  nil,
		Free: func(string) (uint64, bool) { return 1 << 40, true },
	}
}

func leftIn(t *testing.T, dir string) []string {
	t.Helper()

	// The lock takes an empty folder with it.
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}

	return names
}

func TestStdResumesAndUnpacks(t *testing.T) {
	t.Parallel()

	one := cas(compiler)
	data, lib := packStd(t, goodStd()...)
	asked := new(string)
	get := stdFetch(t, data, lib, asked)
	part := filepath.Join(filepath.Dir(get.Dest), strings.TrimPrefix(lib.SHA256, "sha256:")+".part")

	err := os.MkdirAll(filepath.Dir(part), 0o750)
	if err == nil {
		err = os.WriteFile(part, data[:10], 0o600)
	}

	if err == nil {
		err = get.Run(context.Background())
	}

	if err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(filepath.Join(get.Dest, filepath.FromSlash(one.name)))
	if err != nil || string(body) != "proved" || *asked != "bytes="+strconv.Itoa(10)+"-" {
		t.Fatal(err, string(body), *asked)
	}

	if left := leftIn(t, filepath.Dir(get.Dest)); len(left) != 1 || left[0] != "1.0.0" ||
		toolchain.MarkedStd(get.Dest) != lib.SHA256 {
		t.Fatal(left)
	}
}

func TestStdLeavesNothingBehindWhenItIsBad(t *testing.T) {
	t.Parallel()

	good := cas(compiler)
	wrong := good
	wrong.body = "forged"
	kept := outputFile("rattle", compiler)
	other := func(entry string) []stdEntry { return ordered(action(entry), good) }
	node := pb(1, "..") + pb(2, digestOf("inside", 0))
	folder := pb(1, pb(1, node))

	cases := map[string][]stdEntry{
		"outside":  {{name: "../escape", body: "x", kind: tar.TypeReg}},
		"link":     {{name: good.name, body: "/etc/passwd", kind: tar.TypeSymlink}},
		"forged":   {wrong},
		"twice":    {good, good},
		"stderr":   other(kept + pb(8, "/home/someone")),
		"printed":  ordered(action(kept+pb(6, digestOf(compiler, 0))), good),
		"metadata": other(kept + pb(9, "")),
		"repeat":   other(kept + kept),
		"size": other(
			pb(2, pb(1, "bazel-out/k8/bin/external/rattle+/a")+pb(2, digestOf(compiler, 1))),
		),
		"missing": other(outputFile("a", "gone")),
		"climbs":  other(outputFile("../../a", compiler)),
		"foreign": other(pb(2, pb(1, "bazel-out/k8/bin/mine")+pb(2, digestOf(compiler, 0)))),
		"surplus": goodStd(cas("poison")),
		"noentry": {good},
		"other":   ordered(action(outputFile("a", "inside")), cas("inside")),
		"name": ordered(action(pb(3, pb(1, "bazel-out/k8/bin/external/rattle+/d")+
			pb(3, digestOf(folder, 0)))), good, cas(folder), cas("inside")),
	}

	for name, entries := range cases {
		data, lib := packStd(t, entries...)
		lib.UnpackedSize = max(lib.UnpackedSize, 1)
		get := stdFetch(t, data, lib, new(string))

		err := get.Run(context.Background())
		if !errors.Is(err, toolchain.ErrVerify) {
			t.Fatal(name, err)
		}

		if left := leftIn(t, filepath.Dir(get.Dest)); len(left) != 0 {
			t.Fatal(name, left)
		}
	}
}

func TestStdACutArchiveIsNoDiskFault(t *testing.T) {
	t.Parallel()

	data, lib := packStd(t, goodStd()...)

	unzip, err := zstd.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	defer unzip.Close()

	plain, err := io.ReadAll(unzip)
	if err != nil {
		t.Fatal(err)
	}

	zipper, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}

	// The first header and a part of its file.
	cut := zipper.EncodeAll(plain[:512+10], nil)
	lib.SHA256, lib.Size = "sha256:"+hexSum(cut), int64(len(cut))
	get := stdFetch(t, cut, lib, new(string))

	err = get.Run(context.Background())
	if !errors.Is(err, toolchain.ErrVerify) || len(leftIn(t, filepath.Dir(get.Dest))) != 0 {
		t.Fatal(err)
	}
}

func TestStdRefusesAWrongHashAnOversizeAndAFullDisk(t *testing.T) {
	t.Parallel()

	data, lib := packStd(t, goodStd()...)

	other := bytes.Clone(data)
	other[len(other)-1]++

	small := *lib
	small.UnpackedSize = 1

	for name, got := range map[string]struct {
		want   error
		served []byte
		lib    toolchain.StdLib
		free   uint64
	}{
		"hash":     {served: other, lib: *lib, free: 1 << 40, want: toolchain.ErrVerify},
		"longer":   {served: append(bytes.Clone(data), 0), lib: *lib, free: 1 << 40, want: toolchain.ErrVerify},
		"unpacked": {served: data, lib: small, free: 1 << 40, want: toolchain.ErrVerify},
		"disk":     {served: data, lib: *lib, free: 1, want: toolchain.ErrRefused},
	} {
		get := stdFetch(t, got.served, &got.lib, new(string))
		get.Free = func(string) (uint64, bool) { return got.free, true }

		err := get.Run(context.Background())
		_, statErr := os.Stat(get.Dest)

		if !errors.Is(err, got.want) || !errors.Is(statErr, os.ErrNotExist) {
			t.Fatal(name, err, statErr)
		}
	}
}

func TestStdTwoRunsAndALooseUmask(t *testing.T) {
	t.Parallel()

	data, lib := packStd(t, goodStd()...)
	get := stdFetch(t, data, lib, new(string))
	done := make(chan error)

	for range 2 {
		go func() { done <- get.Run(context.Background()) }()
	}

	err := errors.Join(<-done, <-done)
	if err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(filepath.Join(get.Dest, filepath.FromSlash(cas(compiler).name)))
	if err != nil || filepath.Separator == '/' && info.Mode().Perm()&0o022 != 0 {
		t.Fatal(err, info.Mode())
	}
}

func TestStdAHostWithoutItAndAFullDiskNameTheRightCommand(t *testing.T) {
	t.Parallel()

	data, lib := packStd(t, goodStd()...)
	get := stdFetch(t, data, lib, new(string))
	gone := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(gone.Close)

	get.Hub.FilesURL = gone.URL

	err := get.Run(context.Background())
	if !errors.Is(err, fetch.ErrNoStd) {
		t.Fatal(err)
	}

	blocked := filepath.Join(t.TempDir(), "file")

	err = os.WriteFile(blocked, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	get.Dest = filepath.Join(blocked, "1.0.0")

	err = get.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "rtly toolchain std") {
		t.Fatal(err)
	}
}

func TestStdReadsWhatThePackingSideWrites(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(filepath.Join("testdata", "std.tar.zst"))
	if err != nil {
		t.Fatal(err)
	}

	lib := &toolchain.StdLib{
		SHA256: "sha256:" + hexSum(data), Size: int64(len(data)), UnpackedSize: 371,
		Compiler: "sha256:" + hexSum([]byte("interface")),
	}
	get := stdFetch(t, data, lib, new(string))

	err = get.Run(context.Background())
	if err != nil || toolchain.MarkedStd(get.Dest) != lib.SHA256 {
		t.Fatal(err)
	}
}

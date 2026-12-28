package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/rattlery/core/archive"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/pack"
)

const (
	stdProof = rattleName
	ownLine  = "build --jobs=2\n"
)

// stdHub serves a toolchain whose package names a standard library of one file.
func proofName() string {
	sum := sha256.Sum256([]byte(stdProof))
	proof := hex.EncodeToString(sum[:])

	return "cas/" + proof[:2] + "/" + proof
}

func protoField(number uint64, value string) string {
	out := binary.AppendUvarint(nil, number<<3|2)

	return string(append(binary.AppendUvarint(out, uint64(len(value))), value...))
}

func provedEntry() [2]string {
	digest := protoField(1, path.Base(proofName())) +
		string(binary.AppendUvarint([]byte{2 << 3}, uint64(len(stdProof))))
	body := protoField(2, protoField(1, "bazel-out/k8/bin/external/rattle+/rattle")+
		protoField(2, digest))
	sum := sha256.Sum256([]byte(body))
	key := hex.EncodeToString(sum[:])

	return [2]string{"ac/" + key[:2] + "/" + key, body}
}

func packedProof(t *testing.T) []byte {
	t.Helper()

	var packed bytes.Buffer

	zipper, err := zstd.NewWriter(&packed)
	if err != nil {
		t.Fatal(err)
	}

	files := tar.NewWriter(zipper)

	for _, one := range [][2]string{provedEntry(), {proofName(), stdProof}} {
		err = errors.Join(err, files.WriteHeader(&tar.Header{ //nolint:exhaustruct_v5 // bare
			Name: one[0], Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(one[1])),
			ModTime: time.Unix(0, 0), Format: tar.FormatUSTAR,
		}))
		_, written := files.Write([]byte(one[1]))
		err = errors.Join(err, written)
	}

	err = errors.Join(err, files.Close(), zipper.Close())
	if err != nil {
		t.Fatal(err)
	}

	return packed.Bytes()
}

func stdHub(t *testing.T) *fetchtest.Hub {
	t.Helper()

	sum := func(data []byte) string {
		digest := sha256.Sum256(data)

		return hex.EncodeToString(digest[:])
	}
	packed := packedProof(t)
	entry := provedEntry()[1]
	info := `{"platform":"x86_64-linux","rattle":"sha256:` + sum([]byte(rattleName)) +
		`","antt":"sha256:` + sum([]byte("antt")) + `","std":{"sha256":"sha256:` +
		sum(packed) + `","size":` + strconv.Itoa(len(packed)) + `,"unpackedSize":` +
		strconv.Itoa(len(stdProof)+len(entry)) + `}}`
	tree := fstest.MapFS{}

	for file, body := range map[string]string{
		"toolchain.json": info, "bin/" + rattleName: rattleName, "bin/" + anttTool: anttTool,
		"src/" + rattleName + "/MODULE.bazel": "module", pack.ManifestFile: "{}",
	} {
		tree[file] = &fstest.MapFile{
			Data: []byte(body), Mode: 0o755, ModTime: time.Time{}, Sys: nil,
		}
	}

	var data bytes.Buffer

	err := archive.Write(&data, tree)
	if err != nil {
		t.Fatal(err)
	}

	served := fetchtest.New(
		t,
		"rattlery",
		"rattle-toolchain",
		map[string][]byte{ver100: data.Bytes()},
	)
	inner, at, body := served.Server.Config.Handler, "/std/"+sum(packed), packed
	served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if req.URL.Path != at {
				inner.ServeHTTP(resp, req)

				return
			}

			_, _ = resp.Write(body) //nolint:errcheck // a test
		})

	return served
}

type stdProject struct {
	got    *fresh
	served *fetchtest.Hub
	cache  string
}

func projectWithStd(t *testing.T) stdProject {
	t.Helper()

	served := stdHub(t)
	got := freshMachine(t, served, "avx2")
	home := filepath.Dir(filepath.Dir(filepath.Dir(bazelHome(t))))

	err := toolchainCmd(got.ctx(), got.deps, []string{wordInstall})
	if err != nil {
		t.Skip("this machine cannot link a toolchain:", err)
	}

	if !strings.Contains(got.out.String(), "on disk): rtly toolchain std\n") {
		t.Fatal(got.out)
	}

	put(t, ".bazelrc", ownLine)
	got.out.Reset()

	return stdProject{
		got: got, served: served,
		cache: filepath.Join(home, ".cache", "rtly", "std", ver100),
	}
}

func (p *stdProject) std(t *testing.T, args ...string) error {
	t.Helper()

	return toolchainCmd(p.got.ctx(), p.got.deps, append([]string{wordStd}, args...))
}

func (p *stdProject) doctor() string {
	var report strings.Builder

	sayStd(p.got.ctx(), &report)

	return report.String()
}

func assertStdUsed(t *testing.T, project *stdProject) {
	t.Helper()

	rc := read(t, ".bazelrc")

	body, err := fs.ReadFile(os.DirFS(project.cache), proofName())
	if err != nil || string(body) != stdProof || offerStd(".") != "" || !usesStd(".") ||
		rc != ownLine+"try-import %workspace%/.rtly/std.bazelrc\n" {
		t.Fatal(rc, err, string(body), project.got.out)
	}

	if said := project.doctor(); !strings.HasPrefix(
		said, "OK    std        standard library for toolchain") {
		t.Fatal(said)
	}
}

func TestToolchainStd(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)

	err := project.std(t)
	if err != nil {
		t.Fatal(err, project.got.out, project.got.errs)
	}

	assertStdUsed(t, &project)

	err = project.std(t, wordOff)
	_, gone := os.Stat(project.cache)

	if err != nil || read(t, ".bazelrc") != ownLine || !errors.Is(gone, os.ErrNotExist) {
		t.Fatal(err, gone)
	}
}

func TestStdRcWinsAndOffSaysToClean(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)

	err := project.std(t)
	if err != nil {
		t.Fatal(err, project.got.out, project.got.errs)
	}

	rc := read(t, filepath.Join(".rtly", "std.bazelrc"))
	shown := "--disk_cache=~/.cache/rtly/std/" + ver100 + "\n"

	if rc != "build "+shown+"test "+shown {
		t.Fatal(rc)
	}

	project.got.out.Reset()

	err = errors.Join(project.std(t), stdCache(project.got.deps, cacheInfo))
	said := project.got.out.String()

	if err != nil || !strings.Contains(said, "Already downloaded:") ||
		!strings.Contains(said, "and the builds that used it") {
		t.Fatal(err, said)
	}

	project.got.out.Reset()

	err = project.std(t, wordOff)
	if err != nil || !strings.Contains(project.got.out.String(), "Run bazel clean") {
		t.Fatal(err, project.got.out)
	}
}

func disputeWarned(said string) bool {
	return strings.Contains(said, "is disputed: bad proofs") && !strings.Contains(said, "std off")
}

func TestDisputedStdIsReportedAndKept(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)

	err := project.std(t)
	if err != nil {
		t.Fatal(err, project.got.out, project.got.errs)
	}

	project.served.Package = `{"versions":[{"version":"` + ver100 + `","disputed":"bad proofs"}]}`

	before := read(t, ".bazelrc")
	said := project.doctor()

	has(t, said, "disputed: bad proofs. Run rtly toolchain std off")

	_, kept := os.Stat(project.cache)
	if kept != nil || read(t, ".bazelrc") != before || !usesStd(".") ||
		strings.Contains(said, "OK    std") {
		t.Fatal(said, kept)
	}

	err = project.std(t)

	_, kept = os.Stat(project.cache)
	if err != nil || kept != nil || !usesStd(".") ||
		!disputeWarned(project.got.errs.String()) {
		t.Fatal(err, kept, project.got.errs)
	}

	offThenDoctorNamesCacheClean(t, &project)
}

func offThenDoctorNamesCacheClean(t *testing.T, project *stdProject) {
	t.Helper()

	err := errors.Join(project.std(t, wordOff), os.MkdirAll(project.cache, 0o750))
	if err != nil {
		t.Fatal(err, project.got.errs)
	}

	has(t, project.doctor(), "Run rtly cache clean")
}

func TestStdNotPublished(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)
	inner := project.served.Server.Config.Handler
	project.served.Server.Config.Handler = http.HandlerFunc(
		func(resp http.ResponseWriter, req *http.Request) {
			if strings.HasPrefix(req.URL.Path, "/std/") {
				http.NotFound(resp, req)

				return
			}

			inner.ServeHTTP(resp, req)
		})

	err := project.std(t)
	if err != nil || !strings.Contains(project.got.out.String(), noStd) ||
		read(t, ".bazelrc") != ownLine {
		t.Fatal(err, project.got.out)
	}
}

func TestStdFolderWithoutItsMarkerIsNotTrusted(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)

	err := project.std(t)
	if err != nil {
		t.Fatal(err, project.got.out, project.got.errs)
	}

	err = os.Remove(filepath.Join(project.cache, "rtly-std.sha256"))
	if err != nil {
		t.Fatal(err)
	}

	if said := project.doctor(); usesStd(".") || !strings.HasPrefix(said, "WARN  std") {
		t.Fatal(said)
	}

	err = project.std(t)
	if err != nil || !usesStd(".") {
		t.Fatal(err, project.got.out)
	}
}

func TestStdIsCountedAndCleaned(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)

	err := project.std(t)
	if err != nil {
		t.Fatal(err, project.got.out, project.got.errs)
	}

	project.got.out.Reset()

	err = errors.Join(stdCache(project.got.deps, cacheInfo), stdCache(project.got.deps, cacheClean))
	_, gone := os.Stat(project.cache)

	if err != nil || !errors.Is(gone, os.ErrNotExist) ||
		!strings.Contains(project.got.out.String(), "Removed ") {
		t.Fatal(err, gone, project.got.out)
	}
}

func TestToolchainRemoveTakesItsStd(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)

	err := project.std(t)
	if err != nil {
		t.Fatal(err, project.got.out, project.got.errs)
	}

	err = toolchainCmd(project.got.ctx(), project.got.deps, []string{cmdRemove, ver100})
	_, gone := os.Stat(project.cache)

	if err != nil || !errors.Is(gone, os.ErrNotExist) || read(t, ".bazelrc") != ownLine {
		t.Fatal(err, gone, project.got.out)
	}
}

func TestStdWarnsWhenItsRcIsNotIgnored(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)

	_, err := pack.Git(context.Background(), ".", "init", "-q")
	if err != nil {
		t.Skip("no git here:", err)
	}

	put(t, filepath.Join(".rtly", ".gitignore"), "pkgs\n")

	err = project.std(t)
	if err != nil || !strings.Contains(project.got.errs.String(), "std.bazelrc") {
		t.Fatal(err, project.got.errs)
	}
}

// Package fetchtest serves a tiny real transparency log for tests.
package fetchtest

import (
	"bytes"
	"cmp"
	"crypto/mldsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/core/canon"
	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/manifest"
	"github.com/rattlery/core/move"
	"github.com/rattlery/core/publish"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hubkeys"
	"github.com/rattlery/rtly/internal/lock"
	"golang.org/x/mod/sumdb/note"
	"golang.org/x/mod/sumdb/tlog"
)

const hexLen = 64

type Hub struct {
	noteSign    note.Signer
	signer      hybrid.Signer
	verdicts    map[string][]byte
	sums        map[string]string
	versions    map[string][]string
	files       map[string][]byte
	Packed      map[string][]byte
	Mutate      func(path string, body []byte) []byte
	Server      *httptest.Server
	claims      map[string]string
	signedAs    map[string]string
	Modules     map[string]string
	Keys        hubkeys.Keys
	signWith    *Key
	lists       map[string][]byte
	asked       []string
	Advisories  string
	Package     string
	Verdict     string
	Sum         string
	hashes      []tlog.Hash
	records     [][]byte
	Archive     []byte
	Witnessed   []byte
	OwnerKeys   []string
	Uploads     []Upload
	Index       int64
	ArchiveHits atomic.Int64
	keyStatus   atomic.Int64
	mu          sync.Mutex
	KeyRequired bool
	legacy      bool
	moving      bool
	MoveLine    int64
}

type Root struct {
	Hash string
	Size int64
}

func Tar(tb testing.TB) []byte {
	tb.Helper()

	return TarWith(tb, "module lib\n")
}

func TarWith(tb testing.TB, source string) []byte {
	tb.Helper()

	return TarManifest(tb, source, "name = \"x\"\n")
}

func TarManifest(tb testing.TB, source, stated string) []byte {
	tb.Helper()

	return TarFiles(tb, source, stated, nil)
}

func TarFiles(tb testing.TB, source, stated string, extra map[string]string) []byte {
	tb.Helper()

	var buf bytes.Buffer

	files := fstest.MapFS{
		"lib.rattle": &fstest.MapFile{
			Data:    []byte(source),
			Mode:    0,
			ModTime: time.Time{},
			Sys:     nil,
		},
		"rattlery.json": &fstest.MapFile{
			Data:    []byte(stated),
			Mode:    0,
			ModTime: time.Time{},
			Sys:     nil,
		},
	}

	for name, text := range extra {
		files[name] = &fstest.MapFile{Data: []byte(text), Mode: 0, ModTime: time.Time{}, Sys: nil}
	}

	err := archive.Write(&buf, files)
	if err != nil {
		tb.Fatal(err)
	}

	return buf.Bytes()
}

type Release struct {
	Time   time.Time
	Claims string
	Data   []byte
}

func New(tb testing.TB, owner, name string, versions map[string][]byte) *Hub {
	tb.Helper()

	releases := make(map[string]Release, len(versions))
	for version, data := range versions {
		releases[version] = Release{
			Time:   time.Time{},
			Claims: "",
			Data:   data,
		}
	}

	return NewWith(tb, owner, name, releases)
}

func NewWith(tb testing.TB, owner, name string, releases map[string]Release) *Hub {
	tb.Helper()

	return NewImported(tb, owner, name, releases, "", "")
}

func NewImported(
	tb testing.TB, owner, name string, releases map[string]Release, kind, publisher string,
) *Hub {
	tb.Helper()

	return build(tb, owner, name, releases, [2]string{kind, publisher}, false)
}

func NewLegacySigned(tb testing.TB, owner, name string, versions map[string][]byte) *Hub {
	tb.Helper()

	releases := make(map[string]Release, len(versions))
	for version, data := range versions {
		releases[version] = Release{Time: time.Time{}, Claims: "{}", Data: data}
	}

	return build(tb, owner, name, releases, [2]string{"", ""}, true)
}

func build(
	tb testing.TB, owner, name string, releases map[string]Release, who [2]string, legacy bool,
) *Hub {
	tb.Helper()

	hub := &Hub{
		Server:    nil,
		Mutate:    nil,
		noteSign:  nil,
		signer:    nil,
		files:     map[string][]byte{},
		Packed:    map[string][]byte{},
		Sum:       "",
		Archive:   nil,
		Witnessed: nil,
		records:   nil,
		hashes:    nil,
		versions:  map[string][]string{},
		Keys:      hubkeys.Keys{Note: nil, Hybrid: hybrid.PublicKey{}, Below: 0},
		Index:     0,
		claims:    map[string]string{},
		Modules:   map[string]string{},
		verdicts:  map[string][]byte{},
		sums:      map[string]string{},

		ArchiveHits: atomic.Int64{},
		Advisories:  "",
		Package:     "",
		Verdict:     "",
		OwnerKeys:   nil,
		Uploads:     nil,
		KeyRequired: false,
		signWith:    nil,
		lists:       map[string][]byte{},
		asked:       nil,
		mu:          sync.Mutex{},
		keyStatus:   atomic.Int64{},
		legacy:      legacy,
		moving:      false,
		MoveLine:    0,
		signedAs:    map[string]string{},
	}

	hub.makeKeys(tb)

	for _, filler := range []string{"a", "b"} {
		hub.appendRecord(tb, fmt.Sprintf(
			`{"kind":"publish","name":%q,"version":"0.0.1","sha256":%q,"size":1}`,
			filler+"/"+filler, strings.Repeat("0", hexLen)))
	}

	for version, release := range releases {
		hub.release(tb, owner+"/"+name, version, &release, who)
	}

	hub.Server = httptest.NewServer(hub.routes(tb))
	tb.Cleanup(hub.Server.Close)

	return hub
}

func (h *Hub) Client() *fetch.Client {
	return &fetch.Client{
		Reuse:      false,
		Asked:      nil,
		HTTP:       nil,
		BeforeLock: nil,
		HubURL:     h.Server.URL,
		FilesURL:   h.Server.URL,
		MirrorURL:  "",
		Keys:       h.Keys,
		CacheDir:   "",
		VendorDir:  "",
		StateDir:   "",
		Have:       nil,
		RootKeys:   nil,
		Offline:    false,
		SumsUp:     false,
		Progress:   nil,
		Notes:      nil,

		Downloading: nil,
		GiveUp:      time.Time{},
		Warnings:    nil,
		RootFloor:   nil,
		AnyTier:     false,
		ShownLevel:  nil,
	}
}

func (h *Hub) AddPackage(tb testing.TB, owner, name string, versions map[string][]byte) {
	tb.Helper()

	for version, data := range versions {
		h.release(
			tb,
			owner+"/"+name,
			version,
			&Release{Time: time.Time{}, Claims: "", Data: data},
			[2]string{"", ""},
		)
	}
}

func (h *Hub) AddMoved(tb testing.TB, short string, versions map[string][]byte) {
	tb.Helper()

	if h.MoveLine == 0 {
		line, err := move.Format("github.com", time.Date(2026, 12, 23, 14, 0, 0, 0, time.UTC))
		if err != nil {
			tb.Fatal(err)
		}

		h.MoveLine = h.appendRecord(tb, strings.TrimSpace(string(line)))
	}

	h.moving = true
	defer func() { h.moving = false }()

	for version, data := range versions {
		h.release(tb, short, version, &Release{Time: time.Time{}, Claims: "", Data: data},
			[2]string{"", ""})
	}
}

func (h *Hub) AddReleases(tb testing.TB, full string, releases map[string]Release) {
	tb.Helper()

	for version, release := range releases {
		h.release(tb, full, version, &release, [2]string{"", ""})
	}
}

func (h *Hub) AddRecheck(tb testing.TB, full, version string, verdict []byte) {
	tb.Helper()

	sum := sha256.Sum256(verdict)
	key := lock.Moved(full) + "/" + version
	h.appendRecord(tb, fmt.Sprintf(
		`{"kind":"recheck","name":%q,"version":%q,"sha256":%q,"checker":"k","result":"match",`+
			`"compiler_hash":"c","toolchain_hash":"t","verdict_sha256":%q,"proved":0,"total":0,`+
			`"differs":0,"time":"2026-12-21T00:00:00Z"}`,
		h.signedAs[key], version, h.sums[key], hex.EncodeToString(sum[:]),
	))
	h.verdicts[key] = verdict
}

func (h *Hub) SetVerdict(full, version string, line []byte) {
	h.verdicts[lock.Moved(full)+"/"+version] = line
}

func (h *Hub) HideVerdict(full, version string) {
	delete(h.verdicts, lock.Moved(full)+"/"+version)
}

func (h *Hub) DropClaims(full, version string) {
	sum := sha256.Sum256([]byte(h.claims[lock.Moved(full)+"/"+version]))
	delete(h.files, hex.EncodeToString(sum[:]))
}

func (h *Hub) Append(tb testing.TB, line string) int64 {
	tb.Helper()

	return h.appendRecord(tb, line)
}

func (h *Hub) Signed(tb testing.TB, line []byte) string {
	tb.Helper()

	envelope, err := hybrid.Seal(h.signer, hybrid.ContextStatement, line)
	if err != nil {
		tb.Fatal(err)
	}

	return string(line) + "\n" + string(envelope) + "\n"
}

func (h *Hub) Grow(tb testing.TB) {
	tb.Helper()

	h.appendRecord(tb, fmt.Sprintf(
		`{"kind":"publish","name":"z/z","version":"0.0.%d","sha256":%q,"size":1}`,
		len(h.records), strings.Repeat("1", hexLen)))
}

func (h *Hub) Root(tb testing.TB) Root {
	tb.Helper()

	size := int64(len(h.records))

	root, err := tlog.TreeHash(size, h)
	if err != nil {
		tb.Fatal(err)
	}

	return Root{Hash: base64.StdEncoding.EncodeToString(root[:]), Size: size}
}

func (h *Hub) ReadHashes(indexes []int64) ([]tlog.Hash, error) {
	out := make([]tlog.Hash, len(indexes))
	for i, idx := range indexes {
		out[i] = h.hashes[idx]
	}

	return out, nil
}

// PadTo grows the log until the next record gets the position index.
func (h *Hub) PadTo(tb testing.TB, index int) {
	tb.Helper()

	for len(h.records) < index {
		h.Grow(tb)
	}
}

// Yank marks a release yanked in the index.
func (h *Hub) Yank(full, version string) {
	shown := lock.Moved(full)
	for i, row := range h.versions[shown] {
		if strings.Contains(row, fmt.Sprintf(`"vers":%q`, version)) {
			h.versions[shown][i] = strings.Replace(row, `"yanked":false`, `"yanked":true`, 1)
		}
	}
}

// Rewrite changes the first record of the log, as a tampering hub would.
func (h *Hub) Rewrite(tb testing.TB) {
	tb.Helper()

	records := h.records
	h.records, h.hashes = nil, nil

	for index, record := range records {
		line, _, _ := strings.Cut(string(record), "\n")
		if index == 0 {
			line = strings.Replace(line, `"size":1`, `"size":2`, 1)
		}

		h.appendRecord(tb, line)
	}
}

func (h *Hub) release(
	tb testing.TB, full, version string, release *Release, who [2]string,
) {
	tb.Helper()

	shown := lock.Moved(full)
	owner, name := lock.SplitName(shown)
	signed, module, extra := shown, manifest.ModuleName(owner, name), ""

	if h.moving {
		signed, module = lock.ShortName(shown), manifest.ModuleName(manifest.Account(owner), name)
		extra = fmt.Sprintf(`,"signed":%q,"moved":%d`, signed, h.MoveLine)
	}

	data := release.Data
	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])
	h.files[hexSum] = data

	stamp := ""

	if release.Claims != "" {
		claimsSum := sha256.Sum256([]byte(release.Claims))
		claimsHex := hex.EncodeToString(claimsSum[:])
		h.files[claimsHex] = []byte(release.Claims)
		stamp = `,"claims_sha256":"` + claimsHex + `"`
	}

	if !release.Time.IsZero() {
		stamp += fmt.Sprintf(`,"time":%q`, release.Time.UTC().Format(time.RFC3339))
	}

	kind := who[0]
	if kind == "" {
		kind = "publish"
	}

	if who[1] != "" {
		stamp += `,"publisher":` + who[1]
	}

	stamp += h.ownerSignature(tb, signed, version, hexSum, release.Claims)

	line := fmt.Sprintf(
		`{"kind":%q,"name":%q,"version":%q,"sha256":%q,"size":%d%s}`,
		kind, signed, version, hexSum, len(data), stamp,
	)
	index := h.appendRecord(tb, line)
	h.claims[shown+"/"+version] = release.Claims
	h.sums[shown+"/"+version] = hexSum
	h.signedAs[shown+"/"+version] = signed
	h.versions[shown] = append(h.versions[shown], fmt.Sprintf(
		`{"name":%q,"vers":%q,"sha256":%q,"size":%d,"yanked":false,"index":%d,"tier":"proved",`+
			`"module":%q%s}`,
		shown, version, hexSum, len(data), index, module, extra,
	))
	h.Index, h.Sum, h.Archive = index, hexSum, data
}

func (h *Hub) ownerSignature(
	tb testing.TB, full, version, hexSum, claims string,
) string {
	tb.Helper()

	switch {
	case h.signWith != nil:
		return keySignature(tb, h.signWith, full, version, hexSum, claims)
	case h.legacy:
		return legacySignature(tb, full, version, hexSum, claims)
	default:
		return ""
	}
}

func legacySignature(tb testing.TB, full, version, hexSum, claims string) string {
	tb.Helper()

	_, signer, err := hybrid.Generate()
	if err != nil {
		tb.Fatal(err)
	}

	text, err := signer.Public().MarshalText()
	if err != nil {
		tb.Fatal(err)
	}

	message, err := publish.LegacyMessage(full, version, hexSum)
	if err != nil {
		tb.Fatal(err)
	}

	sig, err := hybrid.Sign(signer, hybrid.ContextStatement, message)
	if err != nil {
		tb.Fatal(err)
	}

	return fmt.Sprintf(
		`,"publisher_key":%q,"publisher_sig":%q,"claims_sha256":%q`,
		text, canon.EncodeBase64(sig), publish.ClaimsHash([]byte(claims)),
	)
}

func (h *Hub) makeKeys(tb testing.TB) {
	tb.Helper()

	seed, signer, err := hybrid.Generate()
	if err != nil {
		tb.Fatal(err)
	}

	// The checkpoint key is the Ed25519 half of the hub key, as on the real hub.
	edSeed := bytes.NewReader(seed[mldsa.PrivateKeySize:])

	skey, vkey, err := note.GenerateKey(edSeed, "rattlery.dev/log")
	if err != nil {
		tb.Fatal(err)
	}

	h.noteSign, err = note.NewSigner(skey)
	if err != nil {
		tb.Fatal(err)
	}

	verifier, err := note.NewVerifier(vkey)
	if err != nil {
		tb.Fatal(err)
	}

	h.signer = signer
	h.Keys = hubkeys.Keys{Note: verifier, Hybrid: signer.Public(), Below: 0}
}

func (h *Hub) routes(tb testing.TB) *http.ServeMux {
	tb.Helper()

	mux := http.NewServeMux()

	mux.HandleFunc("POST /v0/publish", h.publish(tb))
	mux.HandleFunc("/index/", func(resp http.ResponseWriter, req *http.Request) {
		rows := h.versions[strings.TrimPrefix(req.URL.Path, "/index/")]
		h.write(tb, resp, req, []byte(strings.Join(rows, "\n")+"\n"))
	})
	h.keyRoutes(tb, mux)
	h.noticeRoutes(tb, mux)
	h.moduleRoutes(tb, mux)
	h.archiveRoutes(tb, mux)
	mux.HandleFunc("/log/checkpoint", func(resp http.ResponseWriter, req *http.Request) {
		h.write(tb, resp, req, h.checkpoint(tb))
	})
	mux.HandleFunc("/log/checkpoint.witnessed", func(resp http.ResponseWriter, req *http.Request) {
		if h.Witnessed == nil {
			http.NotFound(resp, req)

			return
		}

		h.write(tb, resp, req, h.Witnessed)
	})
	mux.HandleFunc("/log/entries/", func(resp http.ResponseWriter, req *http.Request) {
		number, err := strconv.Atoi(strings.TrimPrefix(req.URL.Path, "/log/entries/"))
		if err != nil || number < 0 || number >= len(h.records) {
			http.NotFound(resp, req)

			return
		}

		h.write(tb, resp, req, h.records[number])
	})
	mux.HandleFunc("/log/tile/", h.tile(tb))
	mux.HandleFunc("/v0/log/consistency", func(resp http.ResponseWriter, req *http.Request) {
		h.consistency(tb, resp, req)
	})
	mux.HandleFunc("/v0/log/proof/", func(resp http.ResponseWriter, req *http.Request) {
		h.proof(tb, resp, req)
	})

	return mux
}

func (h *Hub) archiveRoutes(tb testing.TB, mux *http.ServeMux) {
	tb.Helper()

	mux.HandleFunc("/v0/archive/", func(resp http.ResponseWriter, req *http.Request) {
		h.ArchiveHits.Add(1)

		target := "/a/" + strings.TrimPrefix(req.URL.Path, "/v0/archive/")

		_, packed := h.Packed[path.Base(target)]
		if packed && req.URL.Query().Get("encoding") == "zstd" {
			target += ".zst"
		}

		resp.Header().Set("Location", target)
		resp.WriteHeader(http.StatusFound)
	})
	mux.HandleFunc("/a/", func(resp http.ResponseWriter, req *http.Request) {
		sum, wantsPacked := strings.CutSuffix(path.Base(req.URL.Path), ".zst")
		data, found := h.files[sum]

		if wantsPacked {
			data = h.Packed[sum]
			found = len(data) != 0
		}

		if !found {
			http.NotFound(resp, req)

			return
		}

		h.write(tb, resp, req, data)
	})
}

func (h *Hub) moduleRoutes(tb testing.TB, mux *http.ServeMux) {
	tb.Helper()

	mux.HandleFunc("/bcr/modules/", func(resp http.ResponseWriter, req *http.Request) {
		text, found := h.Modules[strings.TrimPrefix(req.URL.Path, "/bcr/modules/")]
		if !found {
			http.NotFound(resp, req)

			return
		}

		h.write(tb, resp, req, []byte(text))
	})
}

func (h *Hub) noticeRoutes(tb testing.TB, mux *http.ServeMux) {
	tb.Helper()

	mux.HandleFunc("/v0/advisories", func(resp http.ResponseWriter, req *http.Request) {
		h.write(tb, resp, req, []byte(cmp.Or(h.Advisories, `{"advisories":[]}`)))
	})
	mux.HandleFunc("/v0/packages/", func(resp http.ResponseWriter, req *http.Request) {
		if h.Verdict != "" && strings.HasSuffix(req.URL.Path, "/recheck/signed") {
			h.write(tb, resp, req, []byte(h.Verdict))

			return
		}

		verdict, isVerdict := h.verdicts[strings.TrimSuffix(
			strings.TrimPrefix(req.URL.Path, "/v0/packages/"), "/recheck")]
		if isVerdict && strings.HasSuffix(req.URL.Path, "/recheck") {
			h.write(tb, resp, req, verdict)

			return
		}

		text, found := h.claims[strings.TrimPrefix(req.URL.Path, "/v0/packages/")]
		if !found && h.Package != "" && strings.Count(req.URL.Path, "/") == 5 {
			h.write(tb, resp, req, []byte(h.Package))

			return
		}

		if !found {
			http.NotFound(resp, req)

			return
		}

		h.write(tb, resp, req, []byte(`{"claims":`+text+"}"))
	})
}

func (h *Hub) tile(tb testing.TB) http.HandlerFunc {
	tb.Helper()

	return func(resp http.ResponseWriter, req *http.Request) {
		tile, err := tlog.ParseTilePath(strings.TrimPrefix(req.URL.Path, "/log/"))
		if err != nil {
			http.NotFound(resp, req)

			return
		}

		data, err := tlog.ReadTileData(tile, h)
		if err != nil {
			http.NotFound(resp, req)

			return
		}

		h.write(tb, resp, req, data)
	}
}

func (h *Hub) write(tb testing.TB, resp http.ResponseWriter, req *http.Request, body []byte) {
	tb.Helper()

	if h.Mutate != nil {
		body = h.Mutate(req.URL.Path, body)
	}

	_, err := resp.Write(body) //nolint:gosec // test hub
	if err != nil && !clientGone(req, err) {
		tb.Error(err)
	}
}

// Windows reports an aborted or reset connection with its own numbers.
const (
	errAborted = syscall.Errno(10053)
	errReset   = syscall.Errno(10054)
)

func clientGone(req *http.Request, err error) bool {
	return req.Context().Err() != nil || slices.ContainsFunc([]error{
		net.ErrClosed, http.ErrAbortHandler,
		syscall.EPIPE, syscall.ECONNRESET, syscall.ECONNABORTED, errAborted, errReset,
	}, func(gone error) bool { return errors.Is(err, gone) })
}

func (h *Hub) appendRecord(tb testing.TB, line string) int64 {
	tb.Helper()

	envelope, err := hybrid.Seal(h.signer, hybrid.ContextStatement, []byte(line))
	if err != nil {
		tb.Fatal(err)
	}

	record := []byte(line + "\n" + string(envelope) + "\n")
	index := int64(len(h.records))

	stored, err := tlog.StoredHashes(index, record, h)
	if err != nil {
		tb.Fatal(err)
	}

	h.hashes = append(h.hashes, stored...)
	h.records = append(h.records, record)

	return index
}

func (h *Hub) checkpoint(tb testing.TB) []byte {
	tb.Helper()

	root := h.Root(tb)
	text := fmt.Sprintf("rattlery.dev/log\n%d\n%s\n", root.Size, root.Hash)

	signed, err := note.Sign(&note.Note{Text: text, Sigs: nil, UnverifiedSigs: nil}, h.noteSign)
	if err != nil {
		tb.Fatal(err)
	}

	return signed
}

func hashLines(hashes []tlog.Hash) []byte {
	out := make([]string, 0, len(hashes))

	for _, hash := range hashes {
		out = append(out, base64.StdEncoding.EncodeToString(hash[:]))
	}

	return []byte(strings.Join(out, "\n") + "\n")
}

func (h *Hub) consistency(tb testing.TB, resp http.ResponseWriter, req *http.Request) {
	tb.Helper()

	oldSize, oldErr := strconv.ParseInt(req.URL.Query().Get("old"), 10, 64)
	newSize, newErr := strconv.ParseInt(req.URL.Query().Get("new"), 10, 64)

	if oldErr != nil || newErr != nil {
		http.Error(resp, "bad sizes", http.StatusBadRequest)

		return
	}

	proof, err := tlog.ProveTree(newSize, oldSize, h)
	if err != nil {
		http.Error(resp, err.Error(), http.StatusBadRequest)

		return
	}

	h.write(tb, resp, req, hashLines(proof))
}

func (h *Hub) proof(tb testing.TB, resp http.ResponseWriter, req *http.Request) {
	tb.Helper()

	index, indexErr := strconv.ParseInt(strings.TrimPrefix(req.URL.Path, "/v0/log/proof/"), 10, 64)
	size, sizeErr := strconv.ParseInt(req.URL.Query().Get("size"), 10, 64)

	if indexErr != nil || sizeErr != nil {
		http.Error(resp, "bad request", http.StatusBadRequest)

		return
	}

	proof, err := tlog.ProveRecord(size, index, h)
	if err != nil {
		http.Error(resp, err.Error(), http.StatusBadRequest)

		return
	}

	h.write(tb, resp, req, hashLines(proof))
}

package fetch_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/verify"
)

var errCut = errors.New("the network is cut")

type cutNetwork struct{ t *testing.T }

func (n cutNetwork) RoundTrip(req *http.Request) (*http.Response, error) {
	n.t.Errorf("an offline run asked for %s", req.URL)

	return nil, errCut
}

func offlineClient(t *testing.T, hub *fetchtest.Hub, cache string) (*fetch.Client, *bytes.Buffer) {
	t.Helper()

	var said bytes.Buffer

	client := hub.Client()
	client.CacheDir, client.Offline = cache, true
	client.HTTP = &http.Client{
		Transport: cutNetwork{t: t}, CheckRedirect: nil, Jar: nil, Timeout: 0,
	}
	client.Warnings, client.Notes = &said, &said

	return client, &said
}

//nolint:gocritic,revive // nonamedreturns forbids the names they ask for
func addedOnline(t *testing.T) (*fetchtest.Hub, string, string) {
	t.Helper()

	hub := newHub(t)
	online := hub.Client()
	online.CacheDir = t.TempDir()
	dir := t.TempDir()

	_, err := online.Add(context.Background(), dir, acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	return hub, online.CacheDir, dir
}

func TestOfflineNeverAsksTheMirror(t *testing.T) {
	t.Parallel()

	hub, cache, _ := addedOnline(t)
	client, said := offlineClient(t, hub, cache)
	client.MirrorURL = "https://mirror.invalid"

	_, err := client.FilesOrMirror(context.Background(), "/a/missing")
	if !errors.Is(err, fetch.ErrNotSaved) || said.Len() != 0 {
		t.Fatal(err, said)
	}
}

func TestOfflineAddTakesTheCachedVersion(t *testing.T) {
	t.Parallel()

	hub, cache, _ := addedOnline(t)
	client, said := offlineClient(t, hub, cache)

	_, err := client.Add(context.Background(), t.TempDir(), acmeLib)
	if err != nil {
		t.Fatal(err, said)
	}

	if !strings.Contains(said.String(), "comes from the local cache") ||
		slices.Contains(client.Kinds(), "true") {
		t.Fatal(said)
	}

	client, _ = offlineClient(t, hub, t.TempDir())

	_, err = client.Add(context.Background(), t.TempDir(), acmeLib)
	if !errors.Is(err, fetch.ErrNetwork) ||
		!strings.Contains(err.Error(), "run: rtly add "+acmeLib) {
		t.Fatal(err)
	}
}

func TestOfflineVerifyCountsOnlyWhatItChecked(t *testing.T) {
	t.Parallel()

	hub, cache, dir := addedOnline(t)

	partial := func(cache, leftOut string) {
		t.Helper()

		client, said := offlineClient(t, hub, cache)
		err := verify.AllWith(context.Background(), client, dir)

		var got *verify.PartialError
		if !errors.As(err, &got) || got.Checked != 0 || got.Total != 1 ||
			!errors.Is(err, fetch.ErrNetwork) || !strings.Contains(said.String(), leftOut) {
			t.Fatal(err, said)
		}
	}

	client, said := offlineClient(t, hub, cache)

	err := verify.AllWith(context.Background(), client, dir)
	if err != nil {
		t.Fatal(err, said)
	}

	// An empty cache still compares the files with rtly.lock, but has no log proof.
	partial(t.TempDir(), "offline, not checked: the log proof")

	writeAll(t, installedLib(dir), "changed\n")

	client, said = offlineClient(t, hub, t.TempDir())

	err = verify.AllWith(context.Background(), client, dir)
	if !errors.Is(err, fetch.ErrVerify) || !strings.Contains(err.Error(), "rtly.lock") {
		t.Fatal(err, said)
	}
}

func TestOfflineAddNeedsASavedProof(t *testing.T) {
	t.Parallel()

	hub, cache, _ := addedOnline(t)

	// The archive and the index row stay, as anything could plant them.
	err := os.RemoveAll(filepath.Join(cache, "proof"))
	if err != nil {
		t.Fatal(err)
	}

	client, said := offlineClient(t, hub, cache)
	dir := t.TempDir()

	_, err = client.Add(context.Background(), dir, acmeLib)
	if !errors.Is(err, fetch.ErrNotSaved) ||
		!strings.Contains(err.Error(), "run: rtly add "+acmeLib) {
		t.Fatal(err, said)
	}

	_, statErr := os.Stat(installedLib(dir))
	if !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("installed without a proof", statErr)
	}
}

func TestOfflineDatesThePageOfAPackage(t *testing.T) {
	t.Parallel()

	page := httptest.NewServer(http.HandlerFunc(func(res http.ResponseWriter, _ *http.Request) {
		_, err := io.WriteString(res, "{}")
		if err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(page.Close)

	hub, cache := newHub(t), t.TempDir()
	online := hub.Client()
	online.CacheDir, online.HubURL = cache, page.URL

	_, err := online.Package(context.Background(), acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	client, said := offlineClient(t, hub, cache)
	client.HubURL = page.URL

	_, err = client.Package(context.Background(), acmeLib)

	dated := strings.Contains(said.String(), "what is known of github.com/acme/lib dates from 2")
	if err != nil || !dated {
		t.Fatal(err, said)
	}
}

// dropArchive takes the one archive out of a cache, which is the file named after its sha256.
func dropArchive(t *testing.T, cache string) {
	t.Helper()

	err := os.Remove(onlyFile(t, cache, strings.Repeat("?", 64)))
	if err != nil {
		t.Fatal(err)
	}
}

func TestOfflineAddTakesTheArchiveFromTheInstalledFiles(t *testing.T) {
	t.Parallel()

	hub, cache, dir := addedOnline(t)
	dropArchive(t, cache)

	client, said := offlineClient(t, hub, cache)

	_, err := client.Add(context.Background(), dir, acmeLib)
	if err != nil {
		t.Fatal(err, said)
	}
}

func TestOfflineNamesWhatIsNotSaved(t *testing.T) {
	t.Parallel()

	hub, cache, dir := addedOnline(t)
	client, said := offlineClient(t, hub, t.TempDir())

	_, err := client.Add(context.Background(), dir, acmeLib)
	if !errors.Is(err, fetch.ErrNotSaved) ||
		!strings.Contains(err.Error(), "the version list of "+acmeLib) {
		t.Fatal(err, said)
	}

	dropArchive(t, cache)

	client, said = offlineClient(t, hub, cache)

	_, err = client.Add(context.Background(), t.TempDir(), acmeLib)
	if !errors.Is(err, fetch.ErrNotSaved) ||
		!strings.Contains(err.Error(), "the files of "+acmeLib) {
		t.Fatal(err, said)
	}
}

func TestOfflineTakesAProofOlderThanWhatWasSeen(t *testing.T) {
	t.Parallel()

	hub, cache, dir := addedOnline(t)
	proof := onlyFile(t, cache, "proof", "*", "*")
	old := read(t, proof)

	// Another project on this PC then sees a longer log.
	hub.AddPackage(t, "acme", "other", map[string][]byte{v100: fetchtest.Tar(t)})

	online := hub.Client()
	online.CacheDir = cache

	_, err := online.Add(context.Background(), t.TempDir(), "github.com/acme/other")
	if err != nil {
		t.Fatal(err)
	}

	writeAll(t, proof, old)

	pin := onlyFile(t, cache, "log", "*")
	seen := read(t, pin)
	client, said := offlineClient(t, hub, cache)

	_, err = client.Add(context.Background(), t.TempDir(), acmeLib)

	dated := strings.Contains(said.String(), "what is known of github.com/acme/lib dates from 2")
	if err != nil || !dated {
		t.Fatal(err, said)
	}

	client, said = offlineClient(t, hub, cache)

	err = verify.AllWith(context.Background(), client, dir)
	if err != nil || read(t, pin) != seen {
		t.Fatal(err, said)
	}

	// The same size with another root is another log.
	point := read(t, proof)

	var saved struct {
		Checkpoint []byte `json:"checkpoint"`
	}

	err = json.Unmarshal([]byte(point), &saved)
	if err != nil {
		t.Fatal(err)
	}

	forked := strings.Split(string(saved.Checkpoint), "\n")
	writeAll(t, pin, forked[1]+"\n"+strings.Repeat("A", 43)+"=\n")

	client, said = offlineClient(t, hub, cache)

	err = verify.AllWith(context.Background(), client, dir)
	if !errors.Is(err, fetch.ErrVerify) || !strings.Contains(err.Error(), "different logs") {
		t.Fatal(err, said)
	}
}

func TestOfflineVerifyIgnoresOnlyTheExecutableBit(t *testing.T) {
	t.Parallel()

	var packed bytes.Buffer

	err := archive.Write(&packed, fstest.MapFS{
		"lib.rattle":    mapFile("module lib\n", 0),
		"rattlery.json": mapFile("name = \"x\"\n", 0),
		"run.sh":        mapFile("#!/bin/sh\n", 0o755),
	})
	if err != nil {
		t.Fatal(err)
	}

	hub := fetchtest.New(t, "acme", "lib", map[string][]byte{v100: packed.Bytes()})
	dir := t.TempDir()

	_, err = hub.Client().Add(context.Background(), dir, acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	script := filepath.Join(filepath.Dir(installedLib(dir)), "run.sh")

	// As Windows leaves it, without the executable bit.
	err = os.Chmod(script, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	client, said := offlineClient(t, hub, t.TempDir())

	err = verify.AllWith(context.Background(), client, dir)

	var partial *verify.PartialError
	if !errors.As(err, &partial) {
		t.Fatal(err, said)
	}

	// An older rtly left no note of the executables.
	err = os.RemoveAll(filepath.Join(dir, ".rtly", "exec"))
	if err != nil {
		t.Fatal(err)
	}

	client, said = offlineClient(t, hub, t.TempDir())

	err = verify.AllWith(context.Background(), client, dir)
	if !errors.As(err, &partial) {
		t.Fatal(err, said)
	}

	writeAll(t, script, "#!/bin/sh\nchanged\n")

	client, said = offlineClient(t, hub, t.TempDir())

	err = verify.AllWith(context.Background(), client, dir)
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatal(err, said)
	}
}

func TestOnlineRunsSaveOnlyWhatOfflineNeeds(t *testing.T) {
	t.Parallel()

	_, cache, _ := addedOnline(t)

	kept, err := filepath.Glob(filepath.Join(cache, "http", "*"))
	if err != nil || len(kept) != 2 {
		t.Fatal("want the index row and the package page, got", kept, err)
	}

	files, _, err := fetch.CacheUse(cache, fetch.CacheRemove)
	if err != nil || files < 4 {
		t.Fatal(files, err)
	}

	left, err := filepath.Glob(filepath.Join(cache, "proof", "*", "*"))
	if err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path) //nolint:gosec // a test folder
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func installedLib(dir string) string {
	return filepath.Join(dir, ".rtly", "pkgs", "github.com", "acme", "lib", v100, "lib.rattle")
}

func TestOfflineVerifyStillFailsWhatItCanCheck(t *testing.T) {
	t.Parallel()

	hub, cache, dir := addedOnline(t)

	writeAll(t, installedLib(dir), "changed\n")

	client, said := offlineClient(t, hub, cache)

	err := verify.AllWith(context.Background(), client, dir)
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatal(err, said)
	}

	proofs, err := filepath.Glob(filepath.Join(cache, "proof", "*", "*"))
	if err != nil || len(proofs) == 0 {
		t.Fatal(proofs, err)
	}

	saved := read(t, proofs[0])
	writeAll(t, proofs[0], saved[:len(saved)/2])

	client, said = offlineClient(t, hub, cache)

	err = verify.AllWith(context.Background(), client, dir)
	if !errors.Is(err, fetch.ErrVerify) ||
		!strings.Contains(err.Error(), "is damaged. Once online") {
		t.Fatal(err, said)
	}

	writeAll(t, proofs[0], "{}")

	client, said = offlineClient(t, hub, cache)

	err = verify.AllWith(context.Background(), client, dir)
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatal(err, said)
	}
}

func mapFile(text string, mode fs.FileMode) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(text), Mode: mode, ModTime: time.Time{}, Sys: nil}
}

func onlyFile(t *testing.T, parts ...string) string {
	t.Helper()

	found, err := filepath.Glob(filepath.Join(parts...))
	if err != nil || len(found) != 1 {
		t.Fatal(found, err)
	}

	return found[0]
}

func writeAll(t *testing.T, path, text string) {
	t.Helper()

	err := os.Chmod(path, 0o600)
	if err == nil {
		err = os.WriteFile(path, []byte(text), 0o600)
	}

	if err != nil {
		t.Fatal(err)
	}
}

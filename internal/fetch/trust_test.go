package fetch_test

import (
	"bytes"
	"context"
	"crypto/mldsa"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/logcheck"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/root"
	"golang.org/x/mod/sumdb/note"
)

type rootSite struct {
	signer  hybrid.Signer
	checker hybrid.Signer
	hub     *fetchtest.Hub
	state   string
	body    []byte
	down    bool
	fetched int
}

const rootJSON = "/root.json"

var errDown = errors.New("unreachable")

type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) { return t(req) }

//nolint:ireturn // hybrid returns the interface
func generateSigner(t *testing.T) hybrid.Signer {
	t.Helper()

	_, signer, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	return signer
}

func newRootSite(t *testing.T) *rootSite {
	t.Helper()

	return &rootSite{
		signer: generateSigner(
			t,
		),
		checker: generateSigner(t),
		hub:     newHub(t),
		state:   t.TempDir(),
		body:    nil,
		down:    false,
		fetched: 0,
	}
}

func (s *rootSite) sign(t *testing.T, version int, witnesses ...testWitness) []byte {
	t.Helper()

	vkeys := make([]string, 0, len(witnesses))
	for _, w := range witnesses {
		vkeys = append(vkeys, w.vkey())
	}

	data, err := root.Sign(s.signer, &root.File{
		Format:  1,
		Version: version,
		Root:    root.Keys{Keys: []hybrid.PublicKey{s.signer.Public()}},
		Hub: root.Hub{
			Origin:  logcheck.Origin,
			Keys:    []hybrid.PublicKey{s.hub.Keys.Hybrid},
			Retired: nil,
		},
		Recheck:   root.Keys{Keys: []hybrid.PublicKey{s.checker.Public()}},
		Release:   root.Keys{Keys: []hybrid.PublicKey{}},
		Witnesses: root.Witnesses{Keys: vkeys, Required: len(vkeys)},
		Sources:   []root.Source{{API: "", Static: "https://files.example"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	return data
}

// The client's compiled-in hub key is another hub's, so only the root file can name the right one.
func (s *rootSite) client(t *testing.T) *fetch.Client {
	t.Helper()

	keys, err := logcheck.NewKeys(generateSigner(t).Public())
	if err != nil {
		t.Fatal(err)
	}

	client := s.hub.Client()
	client.Keys = keys
	client.RootKeys = []hybrid.PublicKey{s.signer.Public()}
	client.StateDir = s.state
	client.HTTP = &http.Client{
		Transport: transport(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path != rootJSON {
				return http.DefaultTransport.RoundTrip(req)
			}

			s.fetched++

			if s.down {
				return nil, errDown
			}

			answer := httptest.NewRecorder()
			_, _ = answer.Write(s.body) //nolint:errcheck // a buffer

			return answer.Result(), nil
		}),
		CheckRedirect: nil,
		Jar:           nil,
		Timeout:       0,
	}

	return client
}

func add(t *testing.T, client *fetch.Client, dir string) error {
	t.Helper()

	_, err := client.Add(context.Background(), dir, acmeLib)

	return err //nolint:wrapcheck // the test reads it as it is
}

func TestRootFileNamesTheHubKey(t *testing.T) {
	t.Parallel()

	site := newRootSite(t)
	site.body = site.sign(t, 1)

	err := add(t, site.client(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
}

func TestRootFileSignedByAnotherKeyIsRefused(t *testing.T) {
	t.Parallel()

	site := newRootSite(t)
	other := *site
	other.signer = generateSigner(t)
	site.body = other.sign(t, 9)

	err := add(t, site.client(t), t.TempDir())
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatalf("%v", err)
	}
}

func TestOlderRootFileIsRefused(t *testing.T) {
	t.Parallel()

	site := newRootSite(t)
	site.body = site.sign(t, 2)

	err := add(t, site.client(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	site.body = site.sign(t, 1)

	err = add(t, site.client(t), t.TempDir())
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatalf("%v", err)
	}
}

func TestUnreachableRootFallsBackToTheNewestSeen(t *testing.T) {
	t.Parallel()

	site := newRootSite(t)
	site.down = true

	client := site.client(t)
	client.Keys = site.hub.Keys

	err := add(t, client, t.TempDir())
	if err != nil {
		t.Fatalf("compiled-in keys: %v", err)
	}

	site.down = false
	site.body = site.sign(t, 2)

	err = add(t, site.client(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	site.down = true

	err = add(t, site.client(t), t.TempDir())
	if err != nil {
		t.Fatalf("saved root file: %v", err)
	}
}

func TestOneWitnessDoesNotBlockWhatIsAlreadyWitnessed(t *testing.T) {
	t.Setenv("RTLY_WITNESS_KEYS", "")

	site := newRootSite(t)
	wit := newWitness(t, "w.example")
	site.body = site.sign(t, 1, wit)
	site.hub.Mutate = cosign(wit)

	err := add(t, site.client(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	site.hub.Mutate = nil
	site.hub.AddPackage(t, "acme", "other", map[string][]byte{v100: fetchtest.Tar(t)})

	err = add(t, site.client(t), t.TempDir())
	if err != nil {
		t.Fatalf("a new project: %v", err)
	}

	ahead := t.TempDir()
	open := *site
	open.state = t.TempDir()
	open.body = open.sign(t, 1)

	err = add(t, open.client(t), ahead)
	if err != nil {
		t.Fatal(err)
	}

	pin := filepath.Join(ahead, ".rtly", "checkpoint")
	before, _ := os.ReadFile(pin) //nolint:errcheck,gosec // compared below

	err = add(t, site.client(t), ahead)

	after, _ := os.ReadFile(pin) //nolint:errcheck,gosec // compared below
	if err != nil || len(before) == 0 || !bytes.Equal(before, after) {
		t.Fatalf("a project pinned past the witness: %v %q %q", err, before, after)
	}

	site.state = t.TempDir()

	err = add(t, site.client(t), t.TempDir())
	if err == nil {
		t.Fatal("installed with no witnessed checkpoint at all")
	}
}

func (s *rootSite) warned(t *testing.T) (*fetch.Client, *bytes.Buffer) {
	t.Helper()

	var out bytes.Buffer

	client := s.client(t)
	client.Warnings = &out

	return client, &out
}

func withoutPQNotice(warnings string) string {
	return strings.Replace(warnings, "rtly: the hub's checkpoint has no post-quantum signature, "+
		"so only its classical signature was checked\n", "", 1)
}

func TestAStateFolderThatCannotBeWrittenOnlyWarns(t *testing.T) {
	t.Setenv("RTLY_WITNESS_KEYS", "")

	site := newRootSite(t)
	wit := newWitness(t, "w.example")
	site.body = site.sign(t, 1, wit)
	site.hub.Mutate = cosign(wit)

	blocker := filepath.Join(t.TempDir(), "file")

	err := os.WriteFile(blocker, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	site.state = filepath.Join(blocker, "rtly")
	client, warnings := site.warned(t)
	client.CacheDir = t.TempDir()

	err = add(t, client, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	if strings.Count(withoutPQNotice(warnings.String()), "\n") != 1 ||
		!strings.Contains(warnings.String(), "cannot save") {
		t.Fatalf("%q", warnings)
	}
}

func TestTheBuiltInRootFileIsTheFloor(t *testing.T) {
	t.Setenv("RTLY_WITNESS_KEYS", "")

	site := newRootSite(t)
	wit := newWitness(t, "w.example")
	floor := site.sign(t, 2, wit)
	site.down = true

	client, warnings := site.warned(t)
	client.Keys = site.hub.Keys
	client.RootFloor = floor

	err := add(t, client, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "witness") {
		t.Fatalf("the built-in witness policy was not applied: %v", err)
	}

	said := withoutPQNotice(warnings.String())
	if !strings.HasSuffix(said, ". Going on with the signing keys rtly already has\n") ||
		strings.Contains(said, "root") {
		t.Fatalf("%q", warnings)
	}

	site.down = false
	site.body = site.sign(t, 1)
	client = site.client(t)
	client.RootFloor = floor

	err = add(t, client, t.TempDir())
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatalf("a root file older than the built-in one: %v", err)
	}
}

func TestAnEqualVersionMustHaveEqualBytes(t *testing.T) {
	t.Parallel()

	site := newRootSite(t)
	site.body = site.sign(t, 1)

	err := add(t, site.client(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	site.body = site.sign(t, 1)

	err = add(t, site.client(t), t.TempDir())
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatalf("%v", err)
	}
}

func TestStateFilesAreReplacedNotRewritten(t *testing.T) {
	t.Parallel()

	site := newRootSite(t)
	first := site.sign(t, 1)
	site.body = first

	err := add(t, site.client(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	reader := filepath.Join(site.state, "reader")

	err = os.Link(filepath.Join(site.state, "root.json"), reader)
	if err != nil {
		t.Fatal(err)
	}

	site.body = site.sign(t, 2)

	err = add(t, site.client(t), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	seen, err := os.ReadFile(reader) //nolint:gosec // a test file
	if err != nil || !bytes.Equal(seen, first) {
		t.Fatalf("the saved file was rewritten under a reader: %v", err)
	}
}

func TestTheRootFileIsFetchedOncePerRun(t *testing.T) {
	t.Parallel()

	site := newRootSite(t)
	site.body = site.sign(t, 1)
	client := site.client(t)

	for range 2 {
		err := add(t, client, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
	}

	if site.fetched != 1 {
		t.Fatalf("fetched %d times", site.fetched)
	}
}

func TestAFreshMachineUsesTheWitnessedCheckpoint(t *testing.T) {
	t.Setenv("RTLY_WITNESS_KEYS", "")

	site := newRootSite(t)
	wit := newWitness(t, "w.example")
	site.body = site.sign(t, 1, wit)
	site.hub.Witnessed = cosign(wit)(checkpointPath, get(t, site.hub.Server.URL+checkpointPath))
	site.hub.AddPackage(t, "acme", "other", map[string][]byte{v100: fetchtest.Tar(t)})

	err := add(t, site.client(t), t.TempDir())
	if err != nil {
		t.Fatalf("an entry the witnessed checkpoint covers: %v", err)
	}

	_, err = site.client(t).Add(context.Background(), t.TempDir(), "github.com/acme/other")
	if err == nil || !strings.Contains(err.Error(), "witness has not signed") {
		t.Fatalf("an entry newer than the witnessed checkpoint: %v", err)
	}
}

func get(t *testing.T, url string) []byte {
	t.Helper()

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	body, err := io.ReadAll(resp.Body)

	err = errors.Join(err, resp.Body.Close())
	if err != nil {
		t.Fatal(err)
	}

	return body
}

// retire names a new hub key in the root file and keeps the hub's own as retired below a limit.
func (s *rootSite) retire(t *testing.T, version int, current hybrid.PublicKey, below int64) []byte {
	t.Helper()

	data, err := root.Sign(s.signer, &root.File{
		Format:  1,
		Version: version,
		Root:    root.Keys{Keys: []hybrid.PublicKey{s.signer.Public()}},
		Hub: root.Hub{
			Origin:  logcheck.Origin,
			Keys:    []hybrid.PublicKey{current},
			Retired: []root.Retired{{Key: s.hub.Keys.Hybrid, Below: below}},
		},
		Recheck:   root.Keys{Keys: []hybrid.PublicKey{generateSigner(t).Public()}},
		Release:   root.Keys{Keys: []hybrid.PublicKey{}},
		Witnesses: root.Witnesses{Keys: []string{}, Required: 0},
		Sources:   []root.Source{{API: "", Static: "https://files.example"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	return data
}

func TestARetiredHubKeyVerifiesOnlyBelowItsLimit(t *testing.T) {
	t.Parallel()

	site := newRootSite(t)

	seed, current, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	site.body = site.retire(t, 1, current.Public(), 3)

	err = add(t, site.client(t), t.TempDir())
	if err != nil {
		t.Fatalf("below the limit: %v", err)
	}

	// The checkpoint is now the new key's, and the entry is still signed by the retired one.
	skey, _, err := note.GenerateKey(bytes.NewReader(seed[mldsa.PrivateKeySize:]), logcheck.Origin)
	if err != nil {
		t.Fatal(err)
	}

	signer, err := note.NewSigner(skey)
	if err != nil {
		t.Fatal(err)
	}

	site.hub.Mutate = func(path string, body []byte) []byte {
		if path != checkpointPath {
			return body
		}

		text, _, _ := strings.Cut(string(body), "\n\n")

		signed, signErr := note.Sign(
			&note.Note{Text: text + "\n", Sigs: nil, UnverifiedSigs: nil},
			signer,
		)
		if signErr != nil {
			t.Error(signErr)
		}

		return signed
	}
	site.body = site.retire(t, 2, current.Public(), 3)

	err = add(t, site.client(t), t.TempDir())
	if err != nil {
		t.Fatalf("an old entry under the new key's checkpoint: %v", err)
	}

	site.hub.AddPackage(t, "acme", "other", map[string][]byte{v100: fetchtest.Tar(t)})

	_, err = site.client(t).Add(context.Background(), t.TempDir(), "github.com/acme/other")
	if !errors.Is(err, fetch.ErrVerify) {
		t.Fatalf("a retired key signed an entry at its limit: %v", err)
	}
}

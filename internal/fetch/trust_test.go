package fetch_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/logcheck"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/root"
)

type rootSite struct {
	signer hybrid.Signer
	hub    *fetchtest.Hub
	state  string
	body   []byte
	down   bool
}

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
		signer: generateSigner(t), hub: newHub(t), state: t.TempDir(), body: nil, down: false,
	}
}

func (s *rootSite) sign(t *testing.T, version int, witnesses ...testWitness) []byte {
	t.Helper()

	vkeys := make([]string, 0, len(witnesses))
	for _, w := range witnesses {
		vkeys = append(vkeys, w.vkey())
	}

	data, err := root.Sign(s.signer, &root.File{
		Format:    1,
		Version:   version,
		Root:      root.Keys{Keys: []hybrid.PublicKey{s.signer.Public()}},
		Hub:       root.Hub{Origin: logcheck.Origin, Keys: []hybrid.PublicKey{s.hub.Keys.Hybrid}},
		Recheck:   root.Keys{Keys: []hybrid.PublicKey{generateSigner(t).Public()}},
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
			if req.URL.Path != "/root.json" {
				return http.DefaultTransport.RoundTrip(req)
			}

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

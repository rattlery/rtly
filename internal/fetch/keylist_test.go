package fetch_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const (
	listOwner = "github.com/acme"
	listName  = listOwner + "/geo"
	day       = 24 * time.Hour
)

// keyed is a hub with one owner that has a key, and the folders of one machine.
type keyed struct {
	*fetchtest.Hub

	key          *fetchtest.Key
	state, cache string
	out          bytes.Buffer
	added        int64
}

func ago(days int) time.Time { return time.Now().Add(-time.Duration(days) * day) }

func newKeyed(t *testing.T) *keyed {
	t.Helper()

	served := fetchtest.New(t, listOwner, "other", map[string][]byte{"0.1.0": fetchtest.Tar(t)})
	machine := &keyed{
		Hub: served, key: fetchtest.NewKey(t), state: t.TempDir(), cache: t.TempDir(),
		added: 0, out: bytes.Buffer{},
	}
	machine.added = machine.AddKey(t, listOwner, machine.key, nil, ago(200))
	machine.ListKeys(t, listOwner, machine.added)

	return machine
}

func (machine *keyed) client() *fetch.Client {
	client := machine.Client()
	client.StateDir, client.CacheDir = machine.state, machine.cache
	client.Reuse = true
	client.Warnings, client.Notes = &machine.out, &machine.out

	return client
}

type logged struct {
	want *fetch.Want
	dir  string
}

// publish logs a version of geo, signed by key, or unsigned without one.
func (machine *keyed) publish(
	t *testing.T,
	version string,
	key *fetchtest.Key,
	when time.Time,
) logged {
	t.Helper()

	data := fetchtest.TarWith(t, "module lib -- "+version+"\n")
	index := machine.AddSigned(t, listName, version, data, key, when)
	spec := fetch.Spec{Owner: listOwner, Name: "geo", Version: version, Signed: "", Moved: 0}

	return logged{dir: t.TempDir(), want: &fetch.Want{
		Spec: spec, Version: version, SHA256: machine.Sum, Size: int64(len(data)), Index: index,
	}}
}

// check runs one run over the version and gives what it printed.
func (machine *keyed) check(t *testing.T, client *fetch.Client, what logged) (string, error) {
	t.Helper()

	machine.out.Reset()

	_, err := client.CheckLog(t.Context(), what.dir, what.want)

	return machine.out.String(), err
}

func (machine *keyed) run(t *testing.T, what logged) (string, error) {
	t.Helper()

	return machine.check(t, machine.client(), what)
}

func (machine *keyed) offline(t *testing.T, what logged) (string, error) {
	t.Helper()

	client := machine.client()
	client.Offline = true

	machine.KeyAsks()

	out, err := machine.check(t, client, what)
	if asked := machine.KeyAsks(); len(asked) != 0 {
		t.Errorf("offline asked for %v", asked)
	}

	return out, err
}

func expect(t *testing.T, step, out string, err error, parts ...string) {
	t.Helper()

	if err != nil {
		t.Fatalf("%s: %v\n%s", step, err, out)
	}

	for _, part := range parts {
		if !strings.Contains(out, part) {
			t.Errorf("%s: no %q in %q", step, part, out)
		}
	}

	if len(parts) == 0 && strings.Contains(out, "key") {
		t.Errorf("%s: said %q", step, out)
	}
}

func stopped(t *testing.T, step string, err error, text string) {
	t.Helper()

	if !errors.Is(err, fetch.ErrVerify) || !strings.Contains(err.Error(), text) {
		t.Fatalf("%s: %v", step, err)
	}
}

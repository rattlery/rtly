package fetch_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

// pageNotFound is the 404 of a file store, which is a page.
func pageNotFound(resp http.ResponseWriter, _ *http.Request) {
	resp.Header().Set("Content-Type", "text/html")
	resp.WriteHeader(http.StatusNotFound)
}

func awayOwners() []string { return []string{"github.com/x", "github.com/y", "github.com/z"} }

func TestOneMissingListLeavesTheHostsInUse(t *testing.T) {
	t.Parallel()

	var files, mirror atomic.Int32

	client := fetchtest.New(t, "acme", "lib", nil).Client()
	client.HubURL = fetchtest.Refused
	client.FilesURL = countedServer(t, &files, pageNotFound)
	client.MirrorURL = countedServer(t, &mirror, answers(http.StatusForbidden))
	client.Reuse = true

	var said strings.Builder

	client.Warnings, client.Notes = &said, &said

	for _, owner := range awayOwners() {
		client.WarmKeys(t.Context(), []fetch.Spec{{Owner: owner, Name: "x", Version: v100}})
	}

	if files.Load() != 3 || mirror.Load() != 0 || said.Len() != 0 {
		t.Errorf("files %d, mirror %d, said %q", files.Load(), mirror.Load(), said.String())
	}
}

func TestARefusedListIsNoAnswerForItsOwnerOnly(t *testing.T) {
	t.Parallel()

	var files atomic.Int32

	client := fetchtest.New(t, "acme", "lib", nil).Client()
	client.HubURL = fetchtest.Refused
	client.FilesURL = countedServer(t, &files, answers(http.StatusForbidden))
	client.MirrorURL, client.Reuse = "", true

	for _, owner := range awayOwners() {
		client.WarmKeys(t.Context(), []fetch.Spec{{Owner: owner, Name: "x", Version: v100}})
	}

	if files.Load() != 3 {
		t.Errorf("%d reads of the files host", files.Load())
	}
}

func TestClientsOfOneCommandAskForAListOnce(t *testing.T) {
	t.Parallel()

	var asked atomic.Int32

	server := countedServer(t, &asked, http.NotFound)
	ctx := fetch.ShareKeys(t.Context())
	specs := []fetch.Spec{{Owner: "github.com/a", Name: "x", Version: v100}}

	for range 3 {
		client := fetchtest.New(t, "acme", "lib", nil).Client()
		client.HubURL, client.Reuse = server, true
		client.WarmKeys(ctx, specs)
	}

	if asked.Load() != 1 {
		t.Errorf("%d reads of the list", asked.Load())
	}
}

func TestAwayHostsAreOneLineAndNoneForAnOwnerWithoutAList(t *testing.T) {
	t.Parallel()

	const line = "key rules not checked"

	machine := newKeyed(t)
	one := machine.publishAs(t, "github.com/bare/one", nil)
	two := machine.publishAs(t, "github.com/plain/two", nil)

	for _, what := range []logged{one, two} {
		out, err := machine.run(t, what)
		expect(t, "online", out, err)
	}

	machine.FailKeys(http.StatusInternalServerError)

	for _, what := range []logged{one, two} {
		out, err := machine.run(t, what)
		if err != nil || out != "" {
			t.Errorf("saved as without a list: %v %q", err, out)
		}
	}

	machine.state = t.TempDir()
	client := machine.client()

	var said strings.Builder

	for _, what := range []logged{one, two} {
		out, err := machine.check(t, client, what)
		if err != nil {
			t.Fatal(err)
		}

		_, _ = said.WriteString(out)
	}

	if strings.Count(said.String(), line) != 1 {
		t.Errorf("never asked: %q", said.String())
	}
}

func TestADamagedKeyFileIsNamedOffline(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	what := machine.publish(t, "1.0.0", machine.key, ago(100))

	out, err := machine.run(t, what)
	expect(t, "first use", out, err)

	path := filepath.Join(machine.state, "keys", filepath.FromSlash(listOwner))

	held, err := os.ReadFile(path) //nolint:gosec // a file of this test
	if err != nil {
		t.Fatal(err)
	}

	for name, damaged := range map[string]string{
		"cut": "{", "empty": "", "edited": strings.Replace(string(held), "add", "bad", 1),
	} {
		err = os.WriteFile(path, []byte(damaged), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		out, err = machine.offline(t, what)
		expect(t, name, out, err, "offline, key rules of "+listOwner+" not checked: "+path+
			" is damaged. Delete it and run without --offline.")
	}
}

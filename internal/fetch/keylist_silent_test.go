package fetch_test

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

// filesWithoutLists serves what the hub does, and answers status for every key list.
func filesWithoutLists(t *testing.T, hubURL string, code int) string {
	t.Helper()

	target, err := url.Parse(hubURL)
	if err != nil {
		t.Fatal(err)
	}

	proxy := httputil.NewSingleHostReverseProxy(target)

	return serve(t, func(resp http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, "/keys/") {
			resp.WriteHeader(code)

			return
		}

		proxy.ServeHTTP(resp, req)
	})
}

func TestTheMirrorIsAskedForAListTheFilesHostLacks(t *testing.T) {
	t.Parallel()

	for _, code := range []int{http.StatusNotFound, http.StatusForbidden} {
		machine := newKeyed(t)
		second := fetchtest.NewKey(t)
		added := machine.AddKey(t, listOwner, second, machine.key, ago(150))
		removed := machine.RemoveKey(t, listOwner, second, machine.key, ago(140))
		machine.ListKeys(t, listOwner, machine.added, added, removed)
		what := machine.publish(t, "1.0.0", second, ago(100))

		client := machine.client()
		client.HubURL = fetchtest.Refused
		client.FilesURL = filesWithoutLists(t, machine.Server.URL, code)
		client.MirrorURL = machine.Server.URL

		out, err := machine.check(t, client, what)
		if err == nil || !strings.Contains(err.Error(), "revoked") {
			t.Errorf("files answer %d: %v %q", code, err, out)
		}
	}
}

func TestASignedVersionEndsTheQuietAtOnce(t *testing.T) {
	t.Parallel()

	const want = "could not load the key list of github.com/bare"

	for _, code := range []int{http.StatusForbidden, http.StatusInternalServerError} {
		machine := newKeyed(t)
		unsigned := machine.publishAs(t, "github.com/bare/one", nil)
		signed := machine.publishAs(t, "github.com/bare/two", fetchtest.NewKey(t))

		out, err := machine.run(t, unsigned)
		expect(t, "online", out, err)

		machine.FailKeys(code)

		out, err = machine.run(t, unsigned)
		if err != nil || out != "" {
			t.Errorf("%d, unsigned: %v %q", code, err, out)
		}

		client := machine.client()

		out, err = machine.check(t, client, unsigned)
		expect(t, "unsigned first", out, err)

		out, err = machine.check(t, client, signed)
		expect(t, "then signed in the same run", out, err, want)
	}

	for _, code := range []int{http.StatusForbidden, http.StatusInternalServerError} {
		machine := newKeyed(t)
		unsigned := machine.publishAs(t, "github.com/bare/one", nil)
		signed := machine.publishAs(t, "github.com/bare/two", fetchtest.NewKey(t))

		out, err := machine.run(t, unsigned)
		expect(t, "online", out, err)

		machine.FailKeys(code)

		out, err = machine.run(t, signed)
		expect(t, "signed first", out, err, want)
	}
}

func TestAHubAwayIsOneLineForAllNeverAskedOwners(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)

	versions := make([]logged, 0, 20)

	for i := range 20 {
		full := "github.com/o" + strconv.Itoa(i%10) + "/p" + strconv.Itoa(i)
		versions = append(versions, machine.publishAs(t, full, nil))
	}

	client := machine.client()
	client.HubURL = fetchtest.Refused
	client.FilesURL = filesWithoutLists(t, machine.Server.URL, http.StatusNotFound)
	client.MirrorURL = client.FilesURL

	var said strings.Builder

	for _, what := range versions {
		out, err := machine.check(t, client, what)
		if err != nil {
			t.Fatal(err)
		}

		_, _ = said.WriteString(out)
	}

	if strings.Count(said.String(), "key rules") != 1 ||
		!strings.Contains(said.String(), "no host gave a key list") {
		t.Errorf("said %q", said.String())
	}
}

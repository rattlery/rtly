package fetch_test

import (
	"net/http"
	"sync"
	"testing"

	"github.com/rattlery/core/hybrid"
	"github.com/rattlery/core/keyrules"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const (
	saidSaved = "Using the key rules saved at log size"
	saidNone  = "key rules not checked: could not load the key list of " + listOwner
	saidNoOne = "key rules not checked for owners with no saved answer: no host gave a key list"
)

func TestKeyListFirstUseSameNewerAndOffline(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	first := machine.publish(t, "1.0.0", machine.key, ago(100))

	out, err := machine.run(t, first)
	expect(t, "first use", out, err)

	if asked := machine.KeyAsks(); len(asked) != 1 || asked[0] != listOwner {
		t.Errorf("first use asked for %v", asked)
	}

	out, err = machine.run(t, first)
	expect(t, "same as saved", out, err)

	second := fetchtest.NewKey(t)
	added := machine.AddKey(t, listOwner, second, machine.key, ago(50))
	machine.ListKeys(t, listOwner, machine.added, added)
	newer := machine.publish(t, "1.1.0", second, ago(40))

	out, err = machine.run(t, newer)
	expect(t, "newer list", out, err)

	out, err = machine.offline(t, newer)
	expect(t, "offline", out, err, "offline, the key rules of "+listOwner+" date from log size")

	machine.state = t.TempDir()
	out, err = machine.offline(t, newer)
	expect(t, "offline with nothing saved", out, err,
		"offline, not checked: key rules of owners this machine has no saved answer for")
}

func TestKeyListThatCannotBeLoaded(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	what := machine.publish(t, "1.0.0", machine.key, ago(100))
	stranger := machine.publish(t, "1.0.1", fetchtest.NewKey(t), ago(90))

	out, err := machine.run(t, what)
	expect(t, "first use", out, err)

	for status, unchecked := range map[int]string{
		http.StatusInternalServerError: saidNoOne, http.StatusForbidden: saidNone,
	} {
		machine.FailKeys(status)

		out, err = machine.run(t, stranger)
		expect(t, "failing with saved", out, err, "could not load the key list of "+listOwner,
			saidSaved, "which is not in the key list of "+listOwner)

		empty := machine.state
		machine.state = t.TempDir()
		out, err = machine.run(t, what)
		expect(t, "failing with nothing saved", out, err, unchecked)

		machine.state = empty
	}

	machine.FailKeys(0)
	machine.ServeList(listOwner, nil)

	out, err = machine.run(t, what)
	expect(t, "404 with saved", out, err, "could not load the key list", saidSaved)

	machine.state = t.TempDir()
	out, err = machine.run(t, what)
	expect(t, "404, nothing saved, a signed entry", out, err, saidNone)
}

func TestAnOwnerWithoutKeysIsSilent(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	machine.ServeList(listOwner, nil)
	bare := machine.publish(t, "1.0.0", nil, ago(100))

	out, err := machine.run(t, bare)
	expect(t, "404 and no sign of keys", out, err)
}

func TestKeyListThatDoesNotMatchTheLog(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	what := machine.publish(t, "1.0.0", machine.key, ago(100))

	out, err := machine.run(t, what)
	expect(t, "first use", out, err)

	second := fetchtest.NewKey(t)
	added := machine.AddKey(t, listOwner, second, machine.key, ago(50))
	others := machine.AddKey(t, "github.com/other", second, nil, ago(50))

	_, thief, err := hybrid.Generate()
	if err != nil {
		t.Fatal(err)
	}

	forged, err := keyrules.SealList(thief, listOwner, []int64{machine.added, added}, others+1)
	if err != nil {
		t.Fatal(err)
	}

	cases := map[string]func(){
		"another key's signature": func() { machine.ServeList(listOwner, forged) },
		"an entry of another owner": func() {
			machine.ListKeys(t, listOwner, machine.added, others)
		},
		"an entry that is no key entry": func() {
			machine.ListKeys(t, listOwner, machine.added, what.want.Index)
		},
	}

	for name, serve := range cases {
		serve()

		out, err = machine.run(t, what)
		expect(t, name, out, err, "does not match the log", saidSaved)
	}

	saved := machine.state
	machine.state = t.TempDir()
	machine.ServeList(listOwner, forged)

	out, err = machine.run(t, what)
	expect(t, "nothing saved", out, err,
		"key rules not checked: the key list of "+listOwner+" does not match the log")

	machine.state = saved

	machine.ListKeys(t, listOwner, added)
	out, err = machine.run(t, what)
	expect(t, "a list lacking a saved number", out, err,
		"is older than the one saved", "Using the saved one.")
}

func TestARefusedPageAfterAGoodOneKeepsTheRules(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	machine.ServeList(listOwner, nil)
	machine.state = ""
	bare := machine.publish(t, "1.0.0", nil, ago(100))
	machine.Package = `{"key_required":true,"key_required_from":0}`

	_, err := machine.run(t, bare)
	stopped(t, "the page requires a key", err, "needs a publisher key signature")

	machine.Package = ""

	out, err := machine.run(t, bare)
	expect(t, "the page is gone", out, err)

	_, err = machine.offline(t, bare)
	stopped(t, "offline, from the saved page", err, "needs a publisher key signature")
}

func TestRemovedUnknownAndIgnoredKeys(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	second := fetchtest.NewKey(t)
	added := machine.AddKey(t, listOwner, second, machine.key, ago(150))
	before := machine.publish(t, "1.0.0", machine.key, ago(140))
	removed := machine.RemoveKey(t, listOwner, machine.key, second, ago(130))
	unsigned := machine.RemoveUnsigned(t, listOwner, second, ago(120))
	after := machine.publish(t, "1.1.0", machine.key, ago(110))
	stranger := fetchtest.NewKey(t)
	unknown := machine.publish(t, "1.2.0", stranger, ago(100))
	bare := machine.publish(t, "1.3.0", nil, ago(90))
	machine.ListKeys(t, listOwner, machine.added, added, removed, unsigned)

	client := machine.client()
	out, err := machine.check(t, client, before)
	expect(t, "signed before the removal", out, err,
		"changes the keys of "+listOwner+" without a valid signature")

	_, err = machine.check(t, client, after)
	stopped(t, "signed after the removal", err, "is signed by a key revoked at log entry")

	out, err = machine.check(t, client, unknown)
	expect(
		t,
		"an unregistered key",
		out,
		err,
		listName+"@1.2.0 is signed by key "+stranger.ID+", which is not in the key list of "+listOwner,
	)

	out, err = machine.check(t, client, unknown)
	expect(t, "said once in a run", out, err)

	out, err = machine.check(t, client, bare)
	expect(t, "unsigned with keys", out, err, "has no publisher signature")
}

func TestAMarkedKeyWarnsUnlessTheOwnerRefuses(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	second := fetchtest.NewKey(t)
	added := machine.AddKey(t, listOwner, second, machine.key, ago(150))
	stolen := machine.publish(t, "1.0.0", second, ago(140))
	removed := machine.RemoveKey(t, listOwner, second, machine.key, ago(130))
	marked := machine.MarkKey(t, listOwner, second, machine.key, stolen.want.Index, ago(120))
	machine.ListKeys(t, listOwner, machine.added, added, removed, marked)

	out, err := machine.run(t, stolen)
	expect(t, "marked", out, err, "is signed with a compromised key: "+listOwner+" marked key "+
		second.ID+" from log entry")

	refuse := machine.RefuseMarked(t, listOwner, machine.key, ago(110))
	machine.ListKeys(t, listOwner, machine.added, added, removed, marked, refuse)

	_, err = machine.run(t, stolen)
	stopped(t, "the owner refuses marked versions", err,
		"has rtly refuse such versions. Pick another version.")

	_, err = machine.offline(t, stolen)
	stopped(t, "and offline", err, "has rtly refuse such versions")
}

func TestAReplacedKeyIsRefusedAndTheChangeIsToldOnce(t *testing.T) {
	t.Parallel()

	const told = "signing key changed: " + listOwner

	machine := newKeyed(t)
	before := machine.publish(t, "1.0.0", machine.key, ago(20))
	next := fetchtest.NewKey(t)
	reset := machine.ResetKey(t, listOwner, next, ago(10))
	after := machine.publish(t, "1.1.0", machine.key, ago(5))
	renewed := machine.publish(t, "1.2.0", next, ago(4))
	machine.ListKeys(t, listOwner, machine.added, reset)

	out, err := machine.run(t, renewed)
	expect(t, "first use within 90 days", out, err, told)

	out, err = machine.run(t, renewed)
	expect(t, "told once", out, err)

	out, err = machine.run(t, before)
	expect(t, "signed before the request", out, err)

	_, err = machine.run(t, after)
	stopped(t, "the old key", err, listName+" is signed by a key that "+listOwner+" replaced")

	_, err = machine.offline(t, after)
	stopped(t, "the old key offline", err, "replaced")
}

func TestAnOldKeyChangeIsToldOnlyToWhoKnewTheOldKey(t *testing.T) {
	t.Parallel()

	const told = "signing key changed"

	machine := newKeyed(t)
	next := fetchtest.NewKey(t)
	first := machine.publish(t, "1.0.0", machine.key, ago(150))

	out, err := machine.run(t, first)
	expect(t, "knows the old key", out, err)

	knew := machine.state
	reset := machine.ResetKey(t, listOwner, next, ago(100))
	renewed := machine.publish(t, "1.1.0", next, ago(90))
	machine.ListKeys(t, listOwner, machine.added, reset)

	out, err = machine.run(t, renewed)
	expect(t, "saved the old key", out, err, told)

	machine.state = t.TempDir()
	out, err = machine.run(t, renewed)
	expect(t, "first use after 90 days", out, err)

	if knew == machine.state {
		t.Fatal("same state")
	}
}

func TestOneRunReadsAnOwnerOnce(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	stranger := fetchtest.NewKey(t)
	versions := []logged{
		machine.publish(t, "1.0.0", stranger, ago(100)),
		machine.publish(t, "1.1.0", stranger, ago(90)),
		machine.publish(t, "1.2.0", stranger, ago(80)),
	}
	machine.ListKeys(t, listOwner, machine.added)

	client := machine.client()
	client.Warnings, client.Notes = nil, nil

	var group sync.WaitGroup

	for _, what := range versions {
		for range 3 {
			group.Go(func() {
				client.WarmKeys(t.Context(), []fetch.Spec{what.want.Spec})

				_, err := client.CheckLog(t.Context(), what.dir, what.want)
				if err != nil {
					t.Error(err)
				}
			})
		}
	}

	group.Wait()

	if asked := machine.KeyAsks(); len(asked) != 1 {
		t.Errorf("asked for %v", asked)
	}
}

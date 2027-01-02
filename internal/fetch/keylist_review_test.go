package fetch_test

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/hub"
)

// clockAt moves the clock of the whole program, so its callers are not parallel.
func clockAt(t *testing.T, by time.Duration) {
	t.Helper()

	before := hub.Now
	hub.Now = func() time.Time { return time.Now().Add(by) }

	t.Cleanup(func() { hub.Now = before })
}

// publishAs logs a version of any package, signed by key, or unsigned without one.
func (machine *keyed) publishAs(t *testing.T, full string, key *fetchtest.Key) logged {
	t.Helper()

	owner, name := full[:strings.LastIndex(full, "/")], full[strings.LastIndex(full, "/")+1:]
	data := fetchtest.TarWith(t, "module "+name+"\n")
	index := machine.AddSigned(t, full, v100, data, key, ago(100))
	spec := fetch.Spec{Owner: owner, Name: name, Version: v100, Signed: "", Moved: 0}

	return logged{dir: t.TempDir(), want: &fetch.Want{
		Spec: spec, Version: v100, SHA256: machine.Sum, Size: int64(len(data)), Index: index,
	}}
}

func TestASilentRunDoesNotUseUpTheKeyChangeNotice(t *testing.T) {
	t.Parallel()

	for _, silent := range []io.Writer{io.Discard, nil} {
		machine := newKeyed(t)
		second := fetchtest.NewKey(t)
		reset := machine.ResetKey(t, listOwner, second, ago(10))
		what := machine.publish(t, "1.0.0", second, ago(5))
		machine.ListKeys(t, listOwner, machine.added, reset)

		client := machine.client()
		client.Warnings, client.Notes = silent, silent

		_, err := machine.check(t, client, what)
		if err != nil {
			t.Fatal(err)
		}

		out, err := machine.run(t, what)
		expect(t, "the first run a person sees", out, err, "signing key changed")

		out, err = machine.run(t, what)
		expect(t, "told once", out, err)
	}
}

func TestAnUnwitnessedNewestEntryKeepsTheRestOfTheList(t *testing.T) {
	t.Setenv("RTLY_WITNESS_KEYS", "")

	machine := newKeyed(t)
	second := fetchtest.NewKey(t)
	added := machine.AddKey(t, listOwner, second, machine.key, ago(150))
	removed := machine.RemoveKey(t, listOwner, machine.key, second, ago(130))
	what := machine.publish(t, "1.0.0", machine.key, ago(110))
	wit := newWitness(t, "w.example")
	machine.Witnessed = cosign(wit)(checkpointPath, get(t, machine.Server.URL+checkpointPath))
	t.Setenv("RTLY_WITNESS_KEYS", wit.vkey())

	third := machine.AddKey(t, listOwner, fetchtest.NewKey(t), second, time.Now())
	machine.ListKeys(t, listOwner, machine.added, added, removed, third)

	out, err := machine.run(t, what)
	stopped(t, "the removal is witnessed", err, "revoked at log entry")

	if !strings.Contains(out, "witness has not signed") {
		t.Errorf("no word about the rest: %q", out)
	}
}

func TestOwnersNamedLikeWindowsDevicesAreSaved(t *testing.T) {
	t.Parallel()

	for _, login := range []string{"aux", "con", "nul", "com1"} {
		owner := "github.com/" + login
		machine := newKeyed(t)
		added := machine.AddKey(t, owner, machine.key, nil, ago(150))
		machine.ListKeys(t, owner, added)
		what := machine.publishAs(t, owner+"/geo", nil)

		_, err := machine.run(t, what)
		if err != nil {
			t.Fatal(err)
		}

		out, err := machine.offline(t, what)
		expect(t, login, out, err, "offline, the key rules of "+owner+" date from")
	}
}

func TestAnUnsignedVersionIsRefusedOnlyOnThePagesSay(t *testing.T) {
	t.Parallel()

	const said = listName + "@1.0.0 has no publisher signature"

	machine := newKeyed(t)
	bare := machine.publish(t, "1.0.0", nil, ago(90))

	out, err := machine.run(t, bare)
	expect(t, "from the list alone", out, err, said)

	out, err = machine.offline(t, bare)
	expect(t, "from the saved list", out, err, said)
}

//nolint:paralleltest // it moves the clock of the whole program
func TestASlowClockDoesNotRefuseWhatTheLogHasAllowed(t *testing.T) {
	machine := newKeyed(t)
	second := fetchtest.NewKey(t)
	added := machine.AddKey(t, listOwner, second, machine.key, ago(150))
	stolen := machine.publish(t, "1.0.0", second, ago(140))
	removed := machine.RemoveKey(t, listOwner, second, machine.key, ago(130))
	marked := machine.MarkKey(t, listOwner, second, machine.key, stolen.want.Index, ago(120))
	refuse := machine.RefuseMarked(t, listOwner, machine.key, ago(110))
	allow := machine.AllowMarked(t, listOwner, machine.key, ago(1))
	machine.ListKeys(t, listOwner, machine.added, added, removed, marked, refuse, allow)
	clockAt(t, -10*day)

	out, err := machine.run(t, stolen)
	expect(t, "allowed again yesterday", out, err, "compromised key",
		"the clock of this machine is behind: the log already has an entry of "+
			ago(1).UTC().Format(time.DateOnly))
}

//nolint:paralleltest // it moves the clock of the whole program
func TestASlowClockDoesNotEndTheWaitEarly(t *testing.T) {
	machine := newKeyed(t)
	reset := machine.ResetKey(t, listOwner, fetchtest.NewKey(t), ago(2))
	what := machine.publish(t, "1.0.0", machine.key, time.Now())
	machine.ListKeys(t, listOwner, machine.added, reset)
	clockAt(t, -20*day)

	out, err := machine.run(t, what)
	expect(t, "a day of the wait left", out, err, toOthers)
}

func TestOfflineIsSilentAboutAnOwnerKnownToHaveNoList(t *testing.T) {
	t.Parallel()

	const line = "offline, not checked: key rules"

	machine := newKeyed(t)
	one := machine.publishAs(t, "github.com/bare/one", nil)
	two := machine.publishAs(t, "github.com/plain/two", nil)

	for _, what := range []logged{one, two} {
		out, err := machine.run(t, what)
		expect(t, "online", out, err)
	}

	for _, what := range []logged{one, two} {
		out, err := machine.offline(t, what)
		expect(t, "asked before", out, err)
	}

	machine.state = t.TempDir()
	client := machine.client()
	client.Offline = true

	said := make([]string, 0, 2)

	for _, what := range []logged{one, two} {
		out, err := machine.check(t, client, what)
		if err != nil {
			t.Fatal(err)
		}

		said = append(said, out)
	}

	all := strings.Join(said, "")
	if strings.Count(all, line) != 1 {
		t.Errorf("never asked: %q", all)
	}
}

func TestHubAwayAndNoListOnTheFilesHost(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	what := machine.publish(t, "1.0.0", machine.key, ago(100))
	machine.ListKeys(t, listOwner, machine.added)
	away := serve(t, status(521))

	check := func(step string) string {
		client := machine.client()
		client.HubURL = away

		out, err := machine.check(t, client, what)
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}

		return out
	}

	_, err := machine.run(t, what)
	if err != nil {
		t.Fatal(err)
	}

	machine.ServeList(listOwner, nil)

	out := check("with a saved list")
	want := "could not load the key list of " + listOwner

	for line := range strings.SplitSeq(out, "\n") {
		if strings.Contains(line, want) && (strings.Contains(line, "404") ||
			strings.Contains(line, "http")) {
			t.Errorf("said %q", line)
		}
	}

	if !strings.Contains(out, want) {
		t.Errorf("with a saved list: no %q in %q", want, out)
	}

	machine.state = t.TempDir()

	// Only a 404 that nothing signed says that there is no list, so it is spoken of.
	if out = check("without one"); !strings.Contains(out, "no host gave a key list: the hub does") {
		t.Errorf("without a saved list: %q", out)
	}
}

func TestAKeyTheListLacksIsNotCalledUnregistered(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	stranger := fetchtest.NewKey(t)
	what := machine.publish(t, "1.0.0", stranger, ago(100))

	out, err := machine.run(t, what)
	expect(
		t,
		"not in the list",
		out,
		err,
		"signed by key "+stranger.ID+", which is not in the key list of "+listOwner+" that rtly has",
		"out of date",
		"clock",
	)

	if !strings.Contains(out, "never registered it") {
		t.Errorf("no third reason: %q", out)
	}
}

func TestAnOwnerThatShowsAKeyIsNoLongerQuietOffline(t *testing.T) {
	t.Parallel()

	const line = "offline, not checked: key rules"

	machine := newKeyed(t)
	bare := machine.publishAs(t, "github.com/bare/one", nil)
	signed := machine.publishAs(t, "github.com/bare/two", fetchtest.NewKey(t))

	out, err := machine.run(t, bare)
	expect(t, "online", out, err)

	out, err = machine.offline(t, bare)
	expect(t, "no list, no keys", out, err)

	_, err = machine.run(t, signed)
	if err != nil {
		t.Fatal(err)
	}

	out, err = machine.offline(t, signed)
	expect(t, "an entry showed a key", out, err, line)

	// The next run without keys saves the hub's answer again, which must not bring the quiet back.
	_, err = machine.run(t, bare)
	if err != nil {
		t.Fatal(err)
	}

	out, err = machine.offline(t, bare)
	expect(t, "and stays known", out, err, line)
}

func TestNoListThatCannotBeSavedIsSilent(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	bare := machine.publishAs(t, "github.com/bare/one", nil)
	blocker := filepath.Join(t.TempDir(), "file")

	err := os.WriteFile(blocker, nil, 0o600)
	if err != nil {
		t.Fatal(err)
	}

	machine.state = filepath.Join(blocker, "rtly")

	out, err := machine.run(t, bare)
	expect(t, "nothing to save to", out, err)

	if strings.Contains(out, "cannot save") {
		t.Errorf("said %q", out)
	}
}

func TestARelayedRunDoesNotUseUpTheKeyChangeNotice(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	second := fetchtest.NewKey(t)
	reset := machine.ResetKey(t, listOwner, second, ago(10))
	what := machine.publish(t, "1.0.0", second, ago(5))
	machine.ListKeys(t, listOwner, machine.added, reset)
	machine.out.Reset()

	_, err := machine.client().CheckLog(fetch.Relayed(t.Context()), what.dir, what.want)
	expect(t, "for a program", machine.out.String(), err, "signing key changed")

	out, err := machine.run(t, what)
	expect(t, "for a person", out, err, "signing key changed")
}

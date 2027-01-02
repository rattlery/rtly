package fetch_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/ownerkey"
)

const (
	toOwner  = "If that was not you, write to security@rattlery.dev."
	toOthers = "unless a registered key cancels it."
)

// asked makes a hub whose owner asked for a new key a day ago, with this machine's key registered.
func asked(t *testing.T) (*keyed, logged, string) {
	t.Helper()

	// No key of the machine that runs the tests.
	t.Setenv(ownerkey.EnvKey, filepath.Join(t.TempDir(), "none.key"))

	machine := newKeyed(t)
	path := filepath.Join(t.TempDir(), "mine.key")

	_, err := ownerkey.Create(path)
	if err != nil {
		t.Fatal(err)
	}

	signer, err := ownerkey.Load(path)
	if err != nil {
		t.Fatal(err)
	}

	text, err := ownerkey.PublicText(signer.Public())
	if err != nil {
		t.Fatal(err)
	}

	mine := &fetchtest.Key{Signer: signer, ID: signer.Public().ID(), Text: text}
	added := machine.AddKey(t, listOwner, mine, machine.key, ago(100))
	reset := machine.ResetKey(t, listOwner, fetchtest.NewKey(t), ago(1))
	what := machine.publish(t, "1.0.0", machine.key, time.Now())
	machine.ListKeys(t, listOwner, machine.added, added, reset)

	return machine, what, path
}

func TestAWaitingRequestIsToldByWhoAsks(t *testing.T) {
	machine, what, path := asked(t)

	out, err := machine.run(t, what)
	expect(t, "someone else", out, err, "a new signing key was asked for "+listOwner, toOthers)

	client := machine.client()
	machine.out.Reset()

	_, err = client.CheckLog(fetch.FreshUpload(t.Context()), what.dir, what.want)
	expect(t, "publishing", machine.out.String(), err, toOwner)

	t.Setenv(ownerkey.EnvKey, path)

	out, err = machine.run(t, what)
	expect(t, "a registered key here", out, err, toOwner)
}

//nolint:paralleltest // it moves the clock of the whole program
func TestASlowClockReadsTheRulesAsOfTheLog(t *testing.T) {
	machine := newKeyed(t)
	reset := machine.ResetKey(t, listOwner, fetchtest.NewKey(t), ago(4))
	what := machine.publish(t, "1.0.0", machine.key, time.Now())
	machine.ListKeys(t, listOwner, machine.added, reset)

	_, err := machine.run(t, what)
	stopped(t, "a right clock", err, "replaced")

	clockAt(t, -2*day)

	_, err = machine.run(t, what)
	stopped(t, "the log shows that the wait is over", err, "replaced")
}

func TestALockedRowIsRestoredUnderTheSavedRules(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	second := fetchtest.NewKey(t)
	added := machine.AddKey(t, listOwner, second, machine.key, ago(150))
	stolen := machine.publish(t, "1.0.0", second, ago(140))
	machine.ListKeys(t, listOwner, machine.added, added)

	dir := t.TempDir()

	_, err := machine.client().Add(t.Context(), dir, listName+"@1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	file, err := lock.Read(dir)
	if err != nil || len(file.Packages) != 1 {
		t.Fatalf("lock %v %v", file, err)
	}

	client := machine.client()
	client.Offline = true

	machine.out.Reset()

	err = client.Restore(t.Context(), dir, &file.Packages[0])
	expect(t, "restored", machine.out.String(), err, "offline, the key rules of "+listOwner)

	removed := machine.RemoveKey(t, listOwner, second, machine.key, ago(130))
	marked := machine.MarkKey(t, listOwner, second, machine.key, stolen.want.Index, ago(120))
	refuse := machine.RefuseMarked(t, listOwner, machine.key, ago(110))
	machine.ListKeys(t, listOwner, machine.added, added, removed, marked, refuse)

	_, err = machine.run(t, stolen)
	stopped(t, "online", err, "has rtly refuse such versions")

	client = machine.client()
	client.Offline = true

	err = client.Restore(t.Context(), dir, &file.Packages[0])
	stopped(t, "restoring", err, "has rtly refuse such versions")
}

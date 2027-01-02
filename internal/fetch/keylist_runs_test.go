package fetch_test

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/verify"
)

// keyedRuns is each command that applies the rules, in a project that the first add fills.
func keyedRuns(t *testing.T, machine *keyed) func(check func(name string, err error)) {
	t.Helper()

	var file lock.File

	dir := t.TempDir()
	add := func() error {
		project := dir
		if file.Packages != nil {
			// A version already in place is not checked again, so a later add is elsewhere.
			project = t.TempDir()
		}

		_, err := machine.client().Add(t.Context(), project, listName+"@1.0.0")
		if err != nil {
			return fmt.Errorf("add: %w", err)
		}

		return nil
	}
	runs := []struct {
		run  func() error
		name string
	}{
		{name: "add", run: add},
		{name: "lock file install", run: func() error {
			return machine.client().InstallLocked(t.Context(), dir, file)
		}},
		{name: "fetch", run: func() error {
			return machine.client().Restore(t.Context(), dir, &file.Packages[0])
		}},
		{name: "verify", run: func() error {
			return verify.AllWith(t.Context(), machine.client(), dir)
		}},
	}

	return func(check func(name string, err error)) {
		t.Helper()

		for _, each := range runs {
			machine.KeyAsks()
			check(each.name, each.run())

			if asked := machine.KeyAsks(); len(asked) != 1 {
				t.Errorf("%s asked for %v", each.name, asked)
			}

			if file.Packages == nil {
				read, err := lock.Read(dir)
				if err != nil {
					t.Fatal(err)
				}

				file = read
			}
		}
	}
}

func TestEveryRunAppliesTheKeyRulesAndReadsTheOwnerOnce(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	second := fetchtest.NewKey(t)
	added := machine.AddKey(t, listOwner, second, machine.key, ago(150))
	stolen := machine.publish(t, "1.0.0", second, ago(140))
	machine.ListKeys(t, listOwner, machine.added, added)

	each := keyedRuns(t, machine)
	each(func(name string, err error) {
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	})

	removed := machine.RemoveKey(t, listOwner, second, machine.key, ago(130))
	marked := machine.MarkKey(t, listOwner, second, machine.key, stolen.want.Index, ago(120))
	refuse := machine.RefuseMarked(t, listOwner, machine.key, ago(110))
	machine.ListKeys(t, listOwner, machine.added, added, removed, marked, refuse)

	each(func(name string, err error) {
		stopped(t, name, err, "has rtly refuse such versions")
	})
}

func TestThirtyPackagesOfTenOwnersCostOneRequestPerOwner(t *testing.T) {
	t.Parallel()

	machine := newKeyed(t)
	client := machine.client()

	specs := make([]fetch.Spec, 0, 30)

	for number := range 30 {
		owner := "github.com/owner" + strconv.Itoa(number%10)
		specs = append(
			specs,
			fetch.Spec{
				Owner: owner, Name: "p" + strconv.Itoa(number), Version: "", Signed: "", Moved: 0,
			},
		)
	}

	client.WarmKeys(t.Context(), specs)
	client.WarmKeys(t.Context(), specs)

	if asked := machine.KeyAsks(); len(asked) != 10 {
		t.Errorf("asked for %v", asked)
	}

	if machine.out.Len() != 0 {
		t.Errorf("said %q", machine.out.String())
	}
}

package fetch_test

import (
	"context"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

//nolint:paralleltest // t.Setenv
func TestTheWaitNamesTheNumberOfWitnessesThatWasSet(t *testing.T) {
	one, two := newWitness(t, "w.test/one"), newWitness(t, "w.test/two")

	for _, set := range []struct{ quorum, env, want string }{
		{quorum: "witness_quorum = 2\n", env: "", want: "rtly waits for 2 witnesses, as set in rtly.toml: 1 so far"},
		{quorum: "", env: "2", want: "rtly waits for 2 witnesses, as set in RTLY_WITNESS_QUORUM: 1 so far"},
		{quorum: "", env: "", want: "the witness has not signed the log up to it yet"},
	} {
		t.Setenv("RTLY_WITNESS_KEYS", "")
		t.Setenv("RTLY_WITNESS_QUORUM", set.env)

		if set.env != "" {
			t.Setenv("RTLY_WITNESS_KEYS", one.vkey()+","+two.vkey())
		}

		hub := importedHub(t, "", "")
		hub.Mutate = cosign(one, two)
		dir := t.TempDir()

		if set.env == "" {
			writeProject(t, dir, []string{one.vkey(), two.vkey()}, 0)

			if set.quorum != "" {
				writeProject(t, dir, []string{one.vkey(), two.vkey()}, 2)
			}
		}

		_, err := hub.Client().Add(context.Background(), dir, acmeLib)
		if err != nil {
			t.Fatal(err)
		}

		hub.Mutate = cosign(one)
		hub.Grow(t)

		spec, err := fetch.ParseSpec(acmeLib)
		if err != nil {
			t.Fatal(err)
		}

		_, err = hub.Client().CheckLog(context.Background(), dir, &fetch.Want{
			Spec: spec, Version: "1.0.2", SHA256: "", Size: -1, Index: hub.Index + 1,
		})
		if err == nil || !waitsForWitness(err) || !strings.Contains(err.Error(), set.want) {
			t.Errorf("want %q, got %v", set.want, err)
		}
	}
}

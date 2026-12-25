package main

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/fetch"
)

func TestRecheckJSONSaysWhetherItMatchesRattlerys(t *testing.T) { //nolint:paralleltest // t.Chdir
	for want, verdicts := range map[string][][]recheck.Property{
		"matches":    {propsOf(true, false)},
		"differs":    {propsOf(true, true)},
		"no_recheck": nil,
	} {
		hub := recheckHub(t, verdicts...)
		t.Chdir(t.TempDir())

		spec, err := fetch.ParseSpec(libName + "@" + ver100)
		if err != nil {
			t.Fatal(err)
		}

		reply := map[string]any{}
		out := replyInto(&bytes.Buffer{}, reply)

		err = runRecheck(
			context.Background(), out, hub.Client(),
			picked(reproducing("sorted"), localHash), spec,
		)
		if fmt.Sprint(reply["rattlery_recheck"]) != want {
			t.Error(want, reply["rattlery_recheck"], err)
		}
	}
}

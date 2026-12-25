package claims_test

import (
	"context"
	"path"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestBinariesLeavesOutWhatAnotherProgramIsMadeFrom(
	t *testing.T,
) {
	home(t)
	t.Setenv("RATTLE_HOME", tree(t, map[string]string{
		path.Join("rattle", moduleBazel):       "module(name = \"rattle\")",
		path.Join("rattle", "build", "rattle"): compiler,
	}))

	out := `{"rule":{"name":"//:bob","ruleInput":["//:bob_with_symbols","//tools/strip:strip"]}}
{"rule":{"name":"//:bob_with_symbols"}}
{"rule":{"name":"//tools/strip:strip"}}
{"rule":{"name":"//bench:speed"}}
`
	query := func(context.Context, string, ...string) ([]byte, error) { return []byte(out), nil }

	got, err := claims.Binaries(context.Background(), query, t.TempDir())
	if err != nil || len(got) != 2 {
		t.Fatal(got, err)
	}

	if got[0].Label() != "//:bob" || got[0].Sample || got[1].Label() != "//bench:speed" ||
		!got[1].Sample {
		t.Fatal(got)
	}
}

func TestBinariesMarksTheHarnessesOfATest(t *testing.T) {
	home(t)
	t.Setenv("RATTLE_HOME", tree(t, map[string]string{
		path.Join("rattle", moduleBazel):       "module(name = \"rattle\")",
		path.Join("rattle", "build", "rattle"): compiler,
	}))

	out := `{"rule":{"name":"//:app","ruleClass":"_binary"}}
{"rule":{"name":"//:unit_harness","ruleClass":"_binary"}}
{"rule":{"name":"//:unit","ruleClass":"_crate_test","ruleInput":["//:unit_harness"]}}
`
	query := func(context.Context, string, ...string) ([]byte, error) { return []byte(out), nil }

	got, err := claims.Binaries(context.Background(), query, t.TempDir())
	if err != nil || len(got) != 2 || got[0].Harness || !got[1].Harness {
		t.Fatal(got, err)
	}
}

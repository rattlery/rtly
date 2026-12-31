package main

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
)

const (
	bareRules = `{"rule":{"name":"//:mylib","attribute":[` + provedAttr + `,` +
		`{"name":"srcs","stringListValue":["//:src/lib.rt"]}]}}`
	bareBuilt = `{"id":{"targetCompleted":{"label":"//:mylib"}},"completed":{"success":true}}` + "\n"
)

func bareSetup(t *testing.T, source string) context.Context {
	t.Helper()

	_, ctx := installSetup(t, "")
	rtlyIn(ctx, t, exitOK, cmdNew, "mylib")

	err := os.WriteFile("mylib/src/lib.rt", []byte(source), newFilePerm)
	if err != nil {
		t.Fatal(err)
	}

	fake := fakeOf(ctx, t)
	fake.query = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if strings.HasPrefix(args[len(args)-1], "let t = ") {
			return []byte("//:mylib_test\n//:mylib_test_harness\n"), nil
		}

		return []byte(bareRules), nil
	}

	return context.WithValue(ctx, builderKey{}, fake)
}

//nolint:paralleltest // bareSetup sets the environment
func TestCheckLeavesOutOnlyEmptyTestBuilds(t *testing.T) {
	var argv []string

	ctx := fakeTester(bareSetup(t, "pub fn f() {}\n"), exitOK, bareBuilt, &argv)
	has(t, rtlyIn(ctx, t, exitOK, cmdCheck, "mylib"),
		"No tests in //:mylib", "Proofs hold for 1 target: //:mylib")

	want := []string{dashes, everything, "-//:mylib_test", "-//:mylib_test_harness"}
	if !slices.Equal(argv[len(argv)-len(want):], want) {
		t.Fatal(argv)
	}

	err := os.WriteFile("mylib/src/lib.rt", []byte(testMarker+"\nfn t() {}\n"), newFilePerm)
	if err != nil {
		t.Fatal(err)
	}

	rtlyIn(ctx, t, exitOK, cmdCheck, "mylib")

	if argv[len(argv)-1] != everything {
		t.Fatal(argv)
	}
}

//nolint:paralleltest // bareSetup sets the environment
func TestCheckProofsBuildsNoTestsAndNamesWhatItChecked(t *testing.T) {
	var argv []string

	ctx := fakeTester(bareSetup(t, testMarker+"\nfn t() {}\n"), exitOK, bareBuilt, &argv)
	got := goalReport(ctx, t, exitOK, cmdCheck, "mylib", flagProofs, flagJSON)

	if !got.Complete || !slices.Equal(got.Files, []string{"src/lib.rt"}) {
		t.Error(got)
	}

	if slices.Contains(argv, everything) || argv[len(argv)-1] != "//:mylib" {
		t.Error(argv)
	}
}

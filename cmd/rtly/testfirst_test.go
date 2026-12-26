package main

import (
	"context"
	"strings"
	"testing"
)

func TestTargetWithoutDashesSaysWhereItGoes(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx := testProject(t)

	for _, name := range []string{cmdTest, cmdCheck} {
		has(t, rtlyIn(ctx, t, exitUsage, name, "//:mylib_test"),
			"goes after --: rtly "+name+" -- //:mylib_test")
	}

	if out := rtlyIn(ctx, t, exitUsage, cmdTest, "gone"); strings.Contains(out, "goes after") {
		t.Fatal(out)
	}
}

func TestCheckKnowsTheStandardLibraryIsReady(t *testing.T) { //nolint:paralleltest // t.Chdir
	project := projectWithStd(t)
	put(t, ".rtly/bazelrc", "")

	check := func() string {
		var argv []string

		ctx := fakeTester(project.got.ctx(), exitOK, builtEvent("//:mylib"), &argv)
		ctx = context.WithValue(ctx, builderKey{}, builder{
			build: nil,
			query: func(context.Context, string, ...string) ([]byte, error) {
				return []byte(ruleLine("//:mylib", provedAttr)), nil
			},
		})

		project.got.out.Reset()

		err := checkCmd(ctx, project.got.deps, nil)
		if err != nil {
			t.Fatal(err, project.got.out, project.got.errs)
		}

		return project.got.out.String()
	}

	cache := projectProofCache(".")

	err := project.std(t)
	if err != nil {
		t.Fatal(err, project.got.out, project.got.errs)
	}

	if out := check(); strings.Contains(out, firstBuild) || cache.kept() {
		t.Fatal(cache.kept(), out)
	}

	err = project.std(t, wordOff)
	if err != nil {
		t.Fatal(err)
	}

	has(t, check(), firstBuild)
}

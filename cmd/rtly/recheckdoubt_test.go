package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/core/claims"
	"github.com/rattlery/core/recheck"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

// The claim of f.2 fits the second clause of f, which is proved, and the second f, which is not.
func doubtfulStatuses(t *testing.T) []recheck.Status {
	t.Helper()

	dir := t.TempDir()
	for name, body := range map[string]string{
		"BUILD": "load(\"@rattle//bazel:rules.bzl\", \"rattle_library\")\n" +
			"rattle_library(name = \"demo\")\n",
		srcLib: "impl A {\n    pub fn f() ensures { c } {}\n}\n" +
			"extern \"C\" {\n    pub fn f() ensures { d };\n}\n" +
			"pub fn f() ensures { a } ensures { b } {}\n",
	} {
		full := filepath.Join(dir, filepath.FromSlash(name))

		err := os.MkdirAll(filepath.Dir(full), 0o750)
		if err != nil {
			t.Fatal(err)
		}

		err = os.WriteFile(full, []byte(body), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}

	bundle, err := claims.Package(
		dir,
		claims.Options{StatedNames: false, RepoRules: false, Sources: nil},
	)
	if err != nil || len(bundle.Libraries) != 1 {
		t.Fatal(err, bundle.Libraries)
	}

	return recheck.BazelStatuses(&bundle.Libraries[0])
}

func TestRecheckSaysWhyAClaimIsInDoubt(t *testing.T) {
	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Data: fetchtest.Tar(t), Claims: `{"compiler_hash":"` +
			compilerHash + `","properties":[{"name":"f.2","status":"proved","covers":"demo::f"}]}`},
	})
	t.Chdir(t.TempDir())

	spec, err := fetch.ParseSpec(libName + "@" + ver100)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer

	reply := map[string]any{}
	pick := picked(fakeRunner{err: nil, statuses: doubtfulStatuses(t)}, localHash)
	err = runRecheck(context.Background(), replyInto(&out, reply), hub.Client(), pick, spec)

	want := `claim f.2 is not proved, since it fits "f.2", which is proved, and "demo::f.2", ` +
		`which is not: give the statement it means, in the claims.json of a new version`
	if err == nil || !strings.Contains(out.String(), want) {
		t.Fatalf("%v: %q", err, out.String())
	}

	rows, ok := reply["claims"].([]claimJSON)
	if !ok || len(rows) != 1 || rows[0].Reason != want || rows[0].Reproduced != notProved {
		t.Fatalf("%+v", reply)
	}
}

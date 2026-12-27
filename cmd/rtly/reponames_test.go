package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/archive"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/lock"
)

func depending(t *testing.T, name string, files map[string]string, deps ...string) []byte {
	t.Helper()

	return fetchtest.TarFiles(t, "module lib\n", manifestText(t, name, ver100, deps...), files)
}

func servedDependents(t *testing.T, stated, labels string, position int) *fetchtest.Hub {
	t.Helper()

	const coil, uses, app = "github.com/acme/coil", "github.com/acme/uses", "github.com/acme/widgets"

	served := fetchtest.New(t, "acme", "coil", map[string][]byte{
		ver100: depending(t, coil, map[string]string{buildBazel: "x"}),
	})
	served.PadTo(t, position)
	served.AddPackage(t, "acme", "uses", map[string][]byte{
		ver100: depending(t, uses, map[string]string{
			moduleFile:              stated,
			"MODULE.bazel.authored": "bazel_dep(name = \"coil\", repo_name = \"planted\")\n",
			buildBazel:              "x(deps = [" + labels + ", \"@planted//:x\"])\n",
		}, coil),
	})
	served.AddPackage(t, "acme", "widgets", map[string][]byte{
		ver100: depending(t, app, map[string]string{
			moduleFile: "bazel_dep(name = \"uses\", repo_name = \"up\")\n",
			buildBazel: "x(deps = [\"@up//:x\"])\n",
		}, uses),
	})

	return served
}

func TestInstallKeepsRepoNamesOfADependency(t *testing.T) { //nolint:paralleltest // t.Chdir
	const (
		uses   = "github.com/acme/uses"
		app    = "github.com/acme/widgets"
		module = "rtly_github.com_acme_coil"
		start  = "bazel_dep(name = \"" + module + "\", version = \"1.0.0\""
	)

	const (
		plain = "bazel_dep(name = \"coil\")\n"
		rule  = `git_repository = use_repo_rule("@bazel_tools//tools/build_defs/repo:git.bzl", "git_repository")` + "\n" +
			`git_repository(name = "coil", remote = "https://github.com/acme/coil.git")` + "\n"
		byName = ", repo_name = \"coil\")\n"
		dep    = `"@coil//:coil"`
	)

	for _, one := range []struct {
		labels, stated, want string
		at                   int
	}{
		{dep, plain, start + byName, 0},
		{`"@coil//:coil", "@` + module + `//:x"`, plain, start + ")\n", 0},
		{dep, rule, start + ")\n", 0},
		{dep, rule, start + byName, fetch.RepoRulesFrom},
	} {
		_, ctx := installSetup(t, "")
		served := servedDependents(t, one.stated, one.labels, one.at)

		runHub(t, served)

		run := fakeOf(labelled(ctx, t, nil, "//:one"), t)
		got, own := "", ""
		ctx = context.WithValue(ctx, builderKey{}, builder{
			query: run.query,
			build: func(ctx context.Context, root string, args ...string) error {
				own = read(t, filepath.Join(root, moduleFile))

				for _, arg := range args {
					_, folder, found := strings.Cut(
						arg,
						"--override_module=rtly_github.com_acme_uses=",
					)
					if found {
						got = read(t, filepath.Join(folder, moduleFile))
					}
				}

				return run.build(ctx, root, args...)
			},
		})

		rtlyIn(ctx, t, exitOK, cmdInstall, app, flagForce)

		if !strings.HasSuffix(got, one.want) || !strings.Contains(own, "repo_name = \"up\"") {
			t.Error(one.labels, got, own)
		}
	}
}

func TestRepoNameGoesOnTheResolvedModule(t *testing.T) {
	t.Parallel()

	const stated, moved = "gitlab.com/bob/lib", "github.com/bob/lib"

	folder := t.TempDir()
	put(t, filepath.Join(folder, archive.ManifestName),
		manifestText(t, "github.com/acme/uses", ver100, moved, stated))
	put(t, filepath.Join(folder, moduleFile), "bazel_dep(name = \"lib\")\n"+
		"git_override(module_name = \"lib\", remote = \"https://gitlab.com/bob/lib.git\")\n")
	put(t, filepath.Join(folder, buildBazel), "x(deps = [\"@lib//:lib\"])\n")

	got := repoNames(folder, []lock.Package{
		{
			Name:      moved,
			Version:   ver100,
			Module:    "rtly_bob_lib",
			SHA256:    "",
			Publisher: "",
			Index:     0,
			Direct:    false,
		},
		{
			Name:      stated,
			Version:   ver100,
			Module:    "",
			SHA256:    "",
			Publisher: "",
			Index:     0,
			Direct:    false,
		},
	}, false)

	_, full := lock.Modules(stated)
	_, name := lock.SplitName(stated)

	if len(got) != 1 || got[full] != name {
		t.Fatal(got)
	}
}

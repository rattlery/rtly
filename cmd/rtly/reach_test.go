package main

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/lock"
)

const statedCoil = "coil"

func TestPinnedModuleGivesAStatedNameOnce(t *testing.T) {
	t.Parallel()

	var row lock.Package

	row.Name, row.Version = "github.com/acme/coil", ver100
	row.Module = "rtly_github.com_acme_coil"
	root := row
	root.Name = "github.com/acme/app"

	author := bazel.ReadModule(`bazel_dep(name = "coil", version = "1.0.0", repo_name = None)`)

	got := string(
		pinnedModule(
			&root,
			[]lock.Package{row},
			map[string]string{row.Module: statedCoil},
			&author,
		),
	)
	if strings.Contains(got, `name = "coil", version`) ||
		!strings.Contains(got, `repo_name = "coil"`) {
		t.Fatal(got)
	}
}

func TestStatedNamesMustLeadToTheLockedDependency(t *testing.T) {
	t.Parallel()

	const module = "rtly_github.com_acme_coil"

	var row lock.Package

	row.Name, row.Module = "github.com/acme/coil", module
	names := reach([]lock.Package{row}, map[string]string{module: statedCoil}, nil)

	for repo, want := range map[string]bool{module + "+": true, "coil+": false, "+repo+coil": false} {
		if locked(map[string]string{statedCoil: repo}, names, nil) != want {
			t.Error(repo)
		}
	}
}

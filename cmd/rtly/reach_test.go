package main

import (
	"testing"

	"github.com/rattlery/rtly/internal/lock"
)

func TestStatedNamesMustLeadToTheLockedDependency(t *testing.T) {
	t.Parallel()

	const module = "rtly_github.com_acme_coil"

	var row lock.Package

	row.Name, row.Module = "github.com/acme/coil", module
	names := reach([]lock.Package{row}, map[string]string{module: "coil"})

	for repo, want := range map[string]bool{module + "+": true, "coil+": false, "+repo+coil": false} {
		if locked(map[string]string{"coil": repo}, names) != want {
			t.Error(repo)
		}
	}
}

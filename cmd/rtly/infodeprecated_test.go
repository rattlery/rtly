package main

import (
	"strings"
	"testing"
)

func TestInfoShowsADeprecation(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := oneHub(t)
	served.Package = `{"name":"github.com/acme/lib","versions":[{"version":"1.0.0"}],` +
		`"deprecated":{"message":"moved","successor":"github.com/acme/new"}}`

	out := mustRun(t, "info", "github.com/acme/lib")
	if !strings.Contains(out, "\nDeprecated: moved\nUse github.com/acme/new instead\n") {
		t.Fatal(out)
	}
}

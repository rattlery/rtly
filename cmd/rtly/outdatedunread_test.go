package main

import (
	"log"
	"strings"
	"testing"
)

func TestOutdatedNeverClaimsUpToDateOverAnUnreadPage(t *testing.T) {
	t.Parallel()

	var out, said strings.Builder

	deps := env{stdout: &out, errlog: log.New(&said, "", 0)}

	sayOutdated(deps, nil, []string{libName})

	err := printOutdatedJSON(deps, nil, []string{libName})
	if err != nil {
		t.Fatal(err)
	}

	has(t, out.String(), "Nothing newer to install.", `"unread"`, libName)

	if strings.Contains(out.String(), "Up to date") {
		t.Error(out.String())
	}
}

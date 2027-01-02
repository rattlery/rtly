package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const uncheckedDisputes = "refuse_disputed = true, but disputes could not be checked for 2 packages: "

func TestADisputeThatCouldNotBeLookedUpIsSaidOnce(t *testing.T) { //nolint:paralleltest // t.Chdir
	served := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: provedClaims, Data: fetchtest.Tar(t)},
	})
	served.AddPackage(t, "acme", "leaf", map[string][]byte{ver100: fetchtest.Tar(t)})
	runHub(t, served)

	mustRun(t, cmdAdd, lib100, leafName)

	served.Package = "{"
	both := uncheckedDisputes + leafName + "@" + ver100 + ", " + libName + "@" + ver100

	for _, name := range []string{cmdFetch, cmdVerify} {
		_, out, errText := runCLI(t, name)
		if strings.Contains(out+errText, "refuse_disputed") {
			t.Errorf("%s with the setting off: %q %q", name, out, errText)
		}
	}

	writeFile(t, "rtly.toml", "refuse_disputed = true\n")

	for _, name := range []string{cmdFetch, cmdVerify, cmdLock} {
		_, out, errText := runCLI(t, name)
		if strings.Count(out+errText, both) != 1 {
			t.Errorf("%s: %q %q", name, out, errText)
		}
	}

	var reply struct {
		Warnings []string `json:"warnings"`
	}

	_, out, _ := runCLI(t, cmdVerify, flagJSON)

	err := json.Unmarshal([]byte(out), &reply)
	if err != nil || !slices.ContainsFunc(reply.Warnings, func(line string) bool {
		return strings.HasPrefix(line, both)
	}) {
		t.Error(err, out)
	}
}

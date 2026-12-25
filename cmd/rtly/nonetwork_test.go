package main

import (
	"strings"
	"testing"
)

const deadHost = "http://127.0.0.1:1"

func TestAddWithNoNetworkSaysTheCauseOnce(t *testing.T) {
	t.Setenv("RTLY_HUB", deadHost)
	t.Setenv("RTLY_FILES", "http://127.0.0.1:2")
	t.Setenv("RTLY_MIRROR", "http://127.0.0.1:3")
	t.Setenv("RTLY_CACHE", t.TempDir())
	t.Chdir(t.TempDir())
	put(t, "MODULE.bazel", "module(name = \"mine\")\n")

	code, out, errText := runCLI(t, cmdAdd, "github.com/acme/lib")
	all := strings.TrimSpace(out + errText)

	if code == exitOK || strings.Contains(all, "mirror") || strings.Count(all, "\n") != 0 {
		t.Fatal(code, all)
	}
}

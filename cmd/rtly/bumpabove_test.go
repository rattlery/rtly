package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBumpAboveThePackagesSaysWhereToRunIt(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, filepath.Join("lib", "MODULE.bazel"), "module(name = \"lib\")\n")
	put(t, filepath.Join("lib", "rattlery.json"),
		`{"name":"github.com/acme/lib","version":"1.0.0"}`)

	code, out, errText := runCLI(t, cmdBump, "patch")
	all := out + errText

	if code == exitOK || !strings.Contains(all, "there is no package here") ||
		!strings.Contains(all, "in a package's folder") || strings.Contains(all, "rtly init") {
		t.Fatal(code, all)
	}
}

func TestBumpAboveProjectsWithoutAPackageDoesNotSayInitHere(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, filepath.Join("lib", "MODULE.bazel"), "module(name = \"lib\")\n")

	code, out, errText := runCLI(t, cmdBump, "patch")
	all := out + errText

	if code == exitOK || !strings.Contains(all, "in a package's folder") ||
		strings.Contains(all, "rtly init") {
		t.Fatal(code, all)
	}
}

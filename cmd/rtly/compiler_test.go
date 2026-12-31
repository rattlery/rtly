package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const otherHash = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

const notYours = "proved with Rattle compiler sha256:aaaaaaaaaaaaaaaa, not yours ("

// localAntt puts an antt on PATH and gives its hash.
func localAntt(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	body := []byte("#!/bin/sh\n")

	for _, name := range []string{anttTool, anttTool + ".exe"} {
		err := os.WriteFile(filepath.Join(dir, name), body, 0o700) //nolint:gosec // a test tool
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Setenv("PATH", dir)

	sum := sha256.Sum256(body)

	return "sha256:" + hex.EncodeToString(sum[:])
}

func provedPackage(publisher, rechecked string) string {
	return `{"latest":"1.0.0","versions":[{"version":"1.0.0","claims":{"compiler_hash":"` +
		publisher + `","rattlec":"0.1.0"},"recheck":{"status":"rechecked","compiler_hash":"` +
		rechecked + `"}}]}`
}

func TestAddNamesAnotherCompilerOnce(t *testing.T) { //nolint:paralleltest // t.Chdir and a hub
	served := oneHub(t)
	served.AddPackage(t, "acme", "leaf", map[string][]byte{ver100: fetchtest.Tar(t)})
	served.Package = provedPackage(otherHash, otherHash)

	yours := localAntt(t)

	out := mustRun(t, cmdAdd, libName, leafName)
	has(t, out, "2 packages (", notYours+yours[:shortHashLen]+")")

	if strings.Count(out, notYours) != 1 {
		t.Fatal(out)
	}

	out = mustRun(t, cmdAdd, libName)
	if strings.Contains(out, notYours) {
		t.Fatal("nothing was brought in", out)
	}
}

func TestAddPutsAnotherCompilerInJSON(t *testing.T) { //nolint:paralleltest // t.Chdir and a hub
	served := oneHub(t)
	served.Package = provedPackage(otherHash, "")
	yours := localAntt(t)

	rows, listed := replyOf(t, mustRun(t, cmdAdd, libName, "--json"))[otherCompilerKey].([]any)
	if !listed || len(rows) != 1 {
		t.Fatal(rows)
	}

	row, ok := rows[0].(map[string]any)
	if !ok || row["compiler_hash"] != otherHash || row["your_compiler_hash"] != yours {
		t.Fatal(rows)
	}
}

func TestAddIsSilentForTheSameOrAnUnknownCompiler(t *testing.T) {
	for name, page := range map[string]func(yours string) string{ //nolint:paralleltest // t.Chdir
		"published with yours": func(yours string) string { return provedPackage(yours, otherHash) },
		"re-checked with yours": func(yours string) string {
			return provedPackage(otherHash, yours)
		},
		"the hub knows none": func(string) string { return provedPackage("", "") },
		"no proofs listed": func(string) string {
			return strings.Replace(provedPackage(otherHash, ""), `"claims"`, `"libraries":[],"claims"`, 1)
		},
		"nothing proved": func(string) string {
			return strings.Replace(provedPackage(otherHash, ""),
				`"claims"`, `"libraries":[{"name":"lib","proved":0,"total":1}],"claims"`, 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			served := oneHub(t)
			served.Package = page(localAntt(t))

			if out := mustRun(t, cmdAdd, libName); strings.Contains(out, notYours) {
				t.Fatal(out)
			}
		})
	}

	t.Run("none here", func(t *testing.T) {
		served := oneHub(t)
		served.Package = provedPackage(otherHash, otherHash)

		t.Setenv("PATH", t.TempDir())

		if out := mustRun(t, cmdAdd, libName); strings.Contains(out, notYours) {
			t.Fatal(out)
		}
	})
}

func TestUpdateNamesAnotherCompiler(t *testing.T) { //nolint:paralleltest // t.Chdir and a hub
	served := settleHub(t)
	mustRun(t, cmdAdd, leafName+"@^1.0")

	served.Package = strings.ReplaceAll(provedPackage(otherHash, ""), "1.0.0", ver110)

	localAntt(t)

	writeFile(t, "rtly.lock", strings.ReplaceAll(readText(t, "rtly.lock"), ver110, ver100))

	has(t, mustRun(t, "update"), leafName+" "+ver110+" was "+notYours)
}

func TestInfoOnADisputedVersion(t *testing.T) { //nolint:paralleltest // t.Chdir and a hub
	served := oneHub(t)
	served.Package = strings.Replace(provedPackage(otherHash, otherHash),
		`"claims"`, `"disputed":"wrong sums","claims"`, 1)

	out := mustRun(t, "info", libName)
	has(t, out, "1.0.0 is disputed: wrong sums\n")

	if strings.Contains(out, "Trust:") || strings.Contains(out, "Proof:") ||
		strings.Contains(out, "Re-check:") {
		t.Fatal(out)
	}
}

func TestInfoShowsTheCompiler(t *testing.T) { //nolint:paralleltest // t.Chdir and a hub
	served := oneHub(t)
	served.Package = provedPackage(otherHash, otherHash)

	has(t, mustRun(t, "info", libName), "Compiler: "+otherHash)
	has(t, mustRun(t, "info", libName, "--json"), `"check_compiler_hash": "`+otherHash)
}

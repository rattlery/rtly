package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
	"github.com/rattlery/rtly/internal/pack"
)

const (
	moduleBazel = "MODULE.bazel"
	depJSON     = "rtly_github.com_acme_leaf"
	depTOML     = "rtly_github.com_acme_app"
)

// hubProject is a library of its own beside a hub that serves github.com/acme/app and github.com/acme/leaf.
func hubProject(t *testing.T) {
	t.Helper()

	served := signedHub(t, fetchtest.Tar(t))
	served.AddPackage(t, "acme", "leaf", map[string][]byte{ver100: fetchtest.Tar(t)})
	runHub(t, served)

	for name, text := range map[string]string{
		moduleBazel: "module(name = \"w\")\nlocal_path_override(\n    module_name = \"rattle\",\n" +
			"    path = \"rattle\",\n)\n",
		"rattle/build/rattle": "compiler",
		"README.md":           "A library.\n",
		ignoreFile:            "rattle/\n",
	} {
		writeIn(t, name, text)
	}

	library(t)
	mustRun(t, cmdInit, "--name", "github.com/acme/gizmos", "--version", ver100, "--license", "MIT")
}

func writeIn(t *testing.T, name, text string) {
	t.Helper()

	err := os.MkdirAll(filepath.Dir(name), 0o750)
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, name, text)
}

func library(t *testing.T, deps ...string) {
	t.Helper()

	labels := make([]string, 1, 1+len(deps))

	labels[0] = "\"@rattle//library/std\""
	for _, dep := range deps {
		labels = append(labels, "\"@"+dep+"//lib:lib\"")
	}

	writeIn(
		t,
		"lib/BUILD.bazel",
		"load(\"@rattle//bazel:rules.bzl\", \"rattle_library\", \"rattle_test\")\n\n"+
			"rattle_library(\n    name = \"lib\",\n    deps = ["+strings.Join(labels, ", ")+"],\n)\n\n"+
			"rattle_test(\n    name = \"lib_test\",\n    size = \"small\",\n    crate = \":lib\",\n)\n",
	)
}

func gathered(t *testing.T) string {
	t.Helper()

	report, err := claims.GatherBazel(
		t.Context(),
		".",
		func(context.Context, string, ...string) error {
			return nil
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	return string(report.Claims)
}

// packed gives the manifest inside what rtly pack writes.
//
//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func packed(t *testing.T) (string, string) {
	t.Helper()

	out := t.TempDir()
	said := mustRun(
		t,
		cmdPack,
		"--out",
		out,
		"--name",
		"github.com/acme/gizmos",
		"--version",
		ver100,
		"--description",
		"A library.",
		"--license",
		"MIT",
		"--toolchain",
		"sha256:3a69602cbbcfee15125c1b9cb9fac5641c5845fc4d87d48b7c32155366984bc9",
	)

	file, err := os.Open(filepath.Join(out, "archive.tar.gz")) //nolint:gosec // a test folder
	if err != nil {
		t.Fatal(err)
	}

	defer file.Close() //nolint:errcheck // read only

	zipped, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}

	for reader := tar.NewReader(zipped); ; {
		head, nextErr := reader.Next()
		if nextErr != nil {
			t.Fatal(nextErr)
		}

		if head.Name == pack.ManifestFile {
			raw, readErr := io.ReadAll(reader)
			if readErr != nil {
				t.Fatal(readErr)
			}

			return string(raw), said
		}
	}
}

func TestInitAddUsePublishNamesTheDependency(t *testing.T) {
	hubProject(t)
	mustRun(t, cmdAdd, "github.com/acme/app")
	library(t, depTOML)

	if got := gathered(t); !strings.Contains(got, "rests on github.com/acme/app "+ver100) ||
		!strings.Contains(got, `"status":"proved"`) {
		t.Fatal(got)
	}

	man, said := packed(t)
	if !strings.Contains(man, `"name":"github.com/acme/app"`) ||
		strings.Contains(said, "Warning: the project names") {
		t.Fatal(man, said)
	}

	// A fresh checkout has rtly.lock and nothing installed.
	err := os.RemoveAll(".rtly")
	if err != nil {
		t.Fatal(err)
	}

	code, out, errText := runCLI(t, cmdPublish, flagDryRun)
	if strings.Contains(out+errText, "not installed") {
		t.Fatal(code, out, errText)
	}

	again, _ := packed(t)
	if again != man {
		t.Fatal(man, again)
	}

	t.Chdir("lib")
	mustRun(t, cmdRemove, "github.com/acme/app")
	t.Chdir("..")
	library(t)

	if man, _ = packed(t); strings.Contains(man, "github.com/acme/app") {
		t.Fatal(man)
	}
}

func TestPublishNamesEveryDependencyUsedOrNot(t *testing.T) {
	hubProject(t)
	mustRun(t, cmdAdd, "github.com/acme/app", "github.com/acme/leaf")
	library(t, depJSON)

	got := gathered(t)
	if !strings.Contains(got, "rests on github.com/acme/leaf "+ver100) ||
		strings.Contains(got, "github.com/acme/app") {
		t.Fatal(got)
	}

	man, _ := packed(t)
	if !strings.Contains(man, `"name":"github.com/acme/app"`) ||
		!strings.Contains(man, `"name":"github.com/acme/leaf"`) {
		t.Fatal(man)
	}

	t.Chdir("lib")

	code, out, errText := runCLI(t, cmdPublish, flagDryRun, "..")
	if strings.Contains(out, "Claims: none") || strings.Contains(out+errText, "not installed") {
		t.Fatal(code, out, errText)
	}
}

func TestAUsedDependencyThatWasNotAddedNamesRtlyAdd(t *testing.T) { //nolint:paralleltest // t.Chdir
	hubProject(t)
	library(t, depJSON)

	_, out, _ := runCLI(t, cmdPublish, flagDryRun)
	if !strings.Contains(out, "run rtly add github.com/acme/leaf") {
		t.Fatal(out)
	}
}

func TestAddBeforeInitIsNoBlocker(t *testing.T) { //nolint:paralleltest // t.Chdir
	hubProject(t)

	err := os.Remove("rattlery.json")
	if err != nil {
		t.Fatal(err)
	}

	mustRun(t, cmdAdd, "github.com/acme/app")
	library(t, depTOML)

	out := mustRun(
		t,
		cmdInit,
		"--name",
		"github.com/acme/gizmos",
		"--version",
		ver100,
		"--license",
		"MIT",
	)
	if strings.Contains(out, "dependency") || strings.Contains(out, "rtly add") {
		t.Fatal(out)
	}
}

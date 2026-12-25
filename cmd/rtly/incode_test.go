package main

import (
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestAddSaysHowCodeNamesThePackage(t *testing.T) { //nolint:paralleltest // t.Chdir
	settleHub(t).AddReleases(t, oneName, map[string]fetchtest.Release{ver100: {
		Time:   time.Time{},
		Claims: `{"properties":[{"name":"safe","covers":"one"},{"name":"p","covers":"one::parse"}]}`,
		Data: fetchtest.TarFiles(t, "module one\n", "{}", map[string]string{
			buildBazel: "rattle_library(name = \"one\")\n",
		}),
	}})

	const named = "such as one::parse. All of them: rtly docs " + oneName

	writeFile(t, buildBazel, "rattle_library(name = \"app\", deps = [])\n")
	has(t, mustRun(t, cmdAdd, oneName), "Added to BUILD.bazel", named)

	writeFile(t, buildBazel, "rattle_library(name = \"a\")\nrattle_binary(name = \"b\")\n")
	has(t, mustRun(t, cmdAdd, oneName), "Use it in a BUILD file", named)
}

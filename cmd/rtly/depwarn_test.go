package main

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
)

func TestUnlistedModuleWarns(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "MODULE.bazel", "bazel_dep(name = \"rtly_rattlery_json\", version = \"0.3.1\")\n")

	_, err := initman.Write(t.Context(), ".", &initman.Options{
		Newest:   nil,
		Released: nil,
		Notes:    nil,
		Name:     "acme/gizmos", Version: ver100, Description: "Widgets", License: "Apache-2.0",
		Toolchain: "sha256:3a69602cbbcfee15125c1b9cb9fac5641c5845fc4d87d48b7c32155366984bc9",
		Host:      "", CI: false, Prebuilt: false, Keywords: nil,
	})
	if err != nil {
		t.Fatal(err)
	}

	got := depWarnings(t.Context(), pack.NewListing("."))
	if len(got) != 1 || !strings.Contains(got[0], "rtly_rattlery_json") {
		t.Errorf("warnings %q", got)
	}
}

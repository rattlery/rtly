package initman_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestInferKeepsTheManifest(t *testing.T) {
	t.Parallel()

	dir := project(t)
	set := options()
	set.Description = "My own description"

	_, err := initman.Write(t.Context(), dir, set)
	if err != nil {
		t.Fatal(err)
	}

	put(t, dir, "README.md", "Another line.\n")
	put(t, dir, "MODULE.bazel", "module(name = \"g\", version = \"2.0.0\")\n")

	got := &initman.Options{
		Newest:   nil,
		Released: nil,
		Notes:    nil,
		Name:     "", Version: "", Description: "", License: "", Toolchain: "", Host: "",
		CI: false, Prebuilt: false, Keywords: nil,
	}

	err = initman.Infer(t.Context(), dir, got)
	if err != nil {
		t.Fatal(err)
	}

	if got.Name != marenGeometry || got.Description != set.Description ||
		got.License != set.License || got.Toolchain != set.Toolchain || got.Version != "2.0.0" {
		t.Errorf("inferred %+v", got)
	}
}

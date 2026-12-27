package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestAddShowsAFewOfManyLibraries(t *testing.T) { //nolint:paralleltest // t.Chdir
	build := fmt.Sprintf(strings.Repeat("rattle_library(name = %q)\n", 5), "a", "b", "c", "d", "e")

	all, out := addBazel(t, map[string]string{buildBazel: build})

	reportLabel(out, &all[0], "", yourTarget)

	has(t, out.String(), "Nothing was added to your BUILD files. This package has 5 libraries",
		"//:c\"\n", "The other 2 are in the BUILD files under .rtly/pkgs/")
	lacks(t, out.String(), "//:d")
}

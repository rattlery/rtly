package main

import "testing"

func TestAddShowsAFewOfManyLibraries(t *testing.T) { //nolint:paralleltest // t.Chdir
	build := ""
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		build += "rattle_library(\n    name = \"" + name + "\",\n)\n"
	}

	all, out := addBazel(t, map[string]string{buildBazel: build})

	reportLabel(out, &all[0])

	has(t, out.String(), "Nothing was added to your BUILD files. This package has 5 libraries",
		"//:c\"]", "The other 2 are in the BUILD files under .rtly/pkgs/")
	lacks(t, out.String(), "//:d")
}

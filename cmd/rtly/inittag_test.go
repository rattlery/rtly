package main

import (
	"os"
	"strings"
	"testing"
)

func TestInitNamesAVersionNoTagHas(t *testing.T) {
	t.Chdir(t.TempDir())
	put(t, "LICENSE", "Permission is hereby granted, free of charge\n")
	put(t, "rattle/README.md", "# c\n\nA library.\n")
	put(t, "rattle/MODULE.bazel", "module(name = \"x\")\n")
	git(t, "init", "-q")
	git(t, "remote", "add", "origin", "https://github.com/acme/anywhere.git")
	commitAll(t)
	tagHere(t, "v0.1.14")
	tagHere(t, "rattle-v0.1.14")

	repo, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	path := os.Getenv("PATH")

	toolchainHub(t)
	t.Setenv("PATH", path)
	t.Chdir(repo)

	said := func(args ...string) string {
		args = append([]string{cmdInit, flagCI, flagName, anyName}, args...)
		code, out, errOut := runCLI(t, append(args, "rattle")...)

		if code != exitOK {
			t.Fatal(code, out, errOut)
		}

		return out + errOut
	}

	for _, step := range []struct {
		tag, want string
		args      []string
	}{
		{"", "rattle-v0.1.14: pass --version 0.1.15", nil},
		{"", "run rtly init --ci --version 0.1.15 rattle", nil},
		{"", "run rtly bump patch in rattle (to 0.1.15)", []string{flagVersion, "0.1.14"}},
		{"rattle-v0.1.15", "run rtly bump 0.1.16 in rattle", []string{flagVersion, "0.1.14"}},
	} {
		if step.tag != "" {
			t.Setenv("PATH", path)
			tagHere(t, step.tag)
		}

		if got := said(step.args...); !strings.Contains(got, step.want) {
			t.Errorf("want %q in %q", step.want, got)
		}
	}
}

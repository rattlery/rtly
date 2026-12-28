package initman_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
)

func put(t *testing.T, dir, name, body string) {
	t.Helper()

	err := os.WriteFile( //nolint:gosec // a temp folder
		filepath.Join(dir, name),
		[]byte(body),
		0o600,
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestInferReadsTheProject(t *testing.T) {
	t.Parallel()

	dir := project(t)
	put(t, dir, "MODULE.bazel", "module(\n    name = \"geometry\",\n    version = \"2.3.4\",\n)\n")
	put(
		t,
		dir,
		"LICENSE",
		"                                 Apache License\n                           Version 2.0, January 2004\n",
	)
	put(t, dir, "README.md", "# geometry\n\n[badge](x)\n\nPlane geometry for Rattle.\n")

	opts := &initman.Options{
		Newest:      nil,
		Released:    nil,
		Name:        "github.com/acme/geometry",
		Version:     "",
		Description: "",
		License:     "",
		Toolchain:   "sha256:3a69602cbbcfee15125c1b9cb9fac5641c5845fc4d87d48b7c32155366984bc9",
		Host:        "",
		Notes:       nil,
		CI:          false,
		Prebuilt:    false,
		Keywords:    nil,
	}

	err := initman.Infer(t.Context(), dir, opts)
	if err != nil {
		t.Fatal(err)
	}

	if opts.Version != "2.3.4" || opts.License != "Apache-2.0" ||
		opts.Description != "Plane geometry for Rattle." {
		t.Errorf("inferred %+v", opts)
	}
}

func TestInferNamesWhatIsMissing(t *testing.T) {
	t.Parallel()

	opts := &initman.Options{
		Newest:      nil,
		Released:    nil,
		Name:        "github.com/acme/geometry",
		Version:     "",
		Description: "",
		License:     "",
		Toolchain:   "",
		Host:        "",
		Notes:       nil,
		CI:          false,
		Prebuilt:    false,
		Keywords:    nil,
	}

	err := initman.Infer(t.Context(), project(t), opts)
	if err == nil {
		t.Fatal("want an error naming the missing flags")
	}
}

func TestCIFilePinsTheReleaseAndInstallsTheToolchain(t *testing.T) {
	t.Parallel()

	pins := map[string]string{
		githubHost: "version: v9.8.7",
		gitlabHost: "ci/gitlab/publish-v9.8.7.yml",
	}

	for host, pin := range pins {
		dir := t.TempDir()

		rel, err := initman.WriteCI(dir, host, "9.8.7")
		if err != nil {
			t.Fatal(err)
		}

		raw, err := os.ReadFile(filepath.Join(dir, rel)) //nolint:gosec // a temp folder
		if err != nil {
			t.Fatal(err)
		}

		body := string(raw)
		if host == gitlabHost {
			body += initman.GitLabTemplate("9.8.7")
		}

		if !strings.Contains(body, pin) || strings.Contains(body, "MODULE.bazel") {
			t.Errorf("%s: want %q and no MODULE.bazel rewrite:\n%s", host, pin, body)
		}

		install := strings.Index(body, "rtly toolchain install")
		if install < 0 || strings.Index(body, "rtly publish --yes") < install ||
			!strings.Contains(body, ".rattle/bin") {
			t.Errorf("%s: publish without the toolchain on PATH:\n%s", host, body)
		}
	}
}

func TestInferAsksForTheToolchainToBeInstalledNotPassed(t *testing.T) {
	empty := t.TempDir()
	t.Setenv("HOME", empty)
	t.Setenv("USERPROFILE", empty)
	t.Setenv("RATTLE_HOME", "")

	dir := project(t)
	put(t, dir, "BUILD", "rattle_library(name = \"geometry\")\n")
	put(t, dir, "MODULE.bazel", "module(name = \"w\")\nbazel_dep(name = \"rattle\")\n")

	opts := new(initman.Options)

	err := initman.Infer(t.Context(), dir, opts)
	if err == nil || strings.Contains(err.Error(), "--toolchain") {
		t.Errorf("got %v", err)
	}

	opts.Name, opts.Description, opts.License = "github.com/acme/shapes", "Shapes.", "MIT"

	err = initman.Infer(t.Context(), dir, opts)
	if err == nil || !errors.Is(err, claims.ErrNoToolchain) {
		t.Errorf("got %v", err)
	}
}

func TestWriteCI(t *testing.T) {
	t.Parallel()

	for host, want := range map[string]string{
		githubHost: filepath.Join(".github", "workflows", "rattlery.yml"),
		gitlabHost: ".gitlab-ci.yml",
	} {
		dir := t.TempDir()

		got, err := initman.WriteCI(dir, host, "9.8.7")
		if err != nil || got != want {
			t.Fatalf("%s: %q %v", host, got, err)
		}

		_, err = initman.WriteCI(dir, host, "9.8.7")
		if err == nil {
			t.Errorf("%s: overwrote an existing file", host)
		}
	}

	for _, host := range []string{githubHost, gitlabHost} {
		dir := t.TempDir()

		rel, err := initman.WriteCI(dir, host, "9.8.7")
		if err != nil {
			t.Fatal(err)
		}

		body, err := os.ReadFile(filepath.Join(dir, rel)) //nolint:gosec // a temp folder
		if err != nil || strings.Contains(string(body), "| sh\n") {
			t.Errorf("%s: pipes a download into a shell: %v", host, err)
		}
	}

	_, err := initman.WriteCI(t.TempDir(), "", "9.8.7")
	if err == nil {
		t.Error("want an error without a host")
	}
}

func TestInferBelowTheRootReadsItsOwnLicenceInAnySpelling(t *testing.T) {
	t.Parallel()

	const mit = "Permission is hereby granted, free of charge\n"

	for own, want := range map[string]string{
		"LICENCE": mit, "License.md": mit, "licence.txt": mit, "license.rt": "",
	} {
		root := t.TempDir()
		dir := filepath.Join(root, "one")

		for _, folder := range []string{filepath.Join(root, ".git"), dir} {
			err := os.MkdirAll(folder, 0o750)
			if err != nil {
				t.Fatal(err)
			}
		}

		put(
			t,
			root,
			"LICENSE",
			"Permission to use, copy, modify, and/or distribute this software.\n",
		)
		put(t, dir, own, mit)

		var opts initman.Options

		err := initman.Infer(t.Context(), dir, &opts)

		expected := pack.LicenceID([]byte(want))
		if want == "" {
			expected = "ISC"
		}

		if opts.License != expected {
			t.Errorf("%s: %q, want %q (%v)", own, opts.License, expected, err)
		}
	}
}

package initman_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestInferReadsTheOriginWithoutGit(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	dir := t.TempDir()
	for _, folder := range []string{"main/.git/worktrees/w", "tree/sub"} {
		err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(folder)), 0o750)
		if err != nil {
			t.Fatal(err)
		}
	}

	put(t, dir, filepath.Join("main", ".git", "config"), "[core]\n\tbare = false\n"+
		"[remote \"origin\"]\n\turl = https://github.com/Maren-K/geometry.git\n")
	put(t, dir, filepath.Join("main", ".git", "worktrees", "w", "commondir"), "../..\n")
	put(t, dir, filepath.Join("tree", ".git"), "gitdir: ../main/.git/worktrees/w\n")

	for project, name := range map[string]string{
		"main": "github.com/maren-k/geometry", "tree/sub": "github.com/maren-k/sub",
	} {
		opts := new(initman.Options)

		err := initman.Infer(t.Context(), filepath.Join(dir, project), opts)
		if !errors.Is(err, initman.ErrMissing) {
			t.Fatal(err)
		}

		if opts.Name != name {
			t.Errorf("%s: name %q", project, opts.Name)
		}
	}
}

func TestInferNamesTheCommandWithoutAnOrigin(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	dir := t.TempDir()
	put(t, dir, "MODULE.bazel", "module(name = \"rattle-dataframe\")\n")

	err := initman.Infer(t.Context(), dir, new(initman.Options))
	want := "run rtly init --name github.com/YOUR-GITHUB-NAME/rattle-dataframe " +
		"--description YOUR-DESCRIPTION --license YOUR-LICENCE-ID"

	if err == nil || !strings.Contains(err.Error(), want) ||
		strings.ContainsAny(err.Error(), "<>") {
		t.Errorf("err = %v", err)
	}

	ciOptions := new(initman.Options)
	ciOptions.CI = true

	err = initman.Infer(t.Context(), dir, ciOptions)
	if err == nil || !strings.Contains(err.Error(), "run rtly init --ci --name ") {
		t.Errorf("err = %v", err)
	}
}

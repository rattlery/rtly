package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/core/envrun"
)

func TestEnvironmentGetsOnlyATrustedRattle(t *testing.T) {
	ctx := envProject(t)

	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	installed := filepath.Join(home, ".rattle", "workspaces", "id", "rattle")
	own := filepath.Join(home, "mine", "rattle")
	other := filepath.Join(home, "other", "rattle")
	put(t, filepath.Join(installed, "MODULE.bazel"), "")
	put(t, filepath.Join(own, "MODULE.bazel"), "module(name = \"rattle\")\n")
	put(t, filepath.Join(own, "build", "rattle"), "")
	put(t, filepath.Join(other, "MODULE.bazel"), "")
	t.Setenv("RATTLE_HOME", filepath.Dir(own))

	base := t.TempDir()
	external := filepath.Join(base, "external", "rattle+")

	err = os.MkdirAll(filepath.Dir(external), 0o750)
	if err != nil {
		t.Fatal(err)
	}

	rig := newEnvRig()
	rig.root = filepath.ToSlash(filepath.Join(base, "execroot", "_main"))

	var argv []string

	for target, want := range map[string]string{
		installed: installed, own: own, other: "", home: "",
		filepath.Join(home, ".rattle"): "", filepath.Dir(installed): "",
	} {
		_ = os.Remove(external) //nolint:errcheck // not there the first time

		err = os.Symlink(target, external)
		if err != nil {
			t.Skip("this host makes no symbolic links: ", err)
		}

		rtlyIn(rig.fake(fakeTester(ctx, exitOK, "", &argv)), t, exitOK, cmdTest)

		if rig.toolchain != want {
			t.Errorf("%s: got %q, want %q", target, rig.toolchain, want)
		}
	}

	hintsRattleHome(ctx, t, rig, external, installed, other)
}

func hintsRattleHome(
	ctx context.Context, t *testing.T, rig *envRig, external, installed, other string,
) {
	t.Helper()

	var argv []string

	rig.result.Status, rig.result.Reason = envrun.StatusUnevaluated, envrun.ReasonUnsupported
	rig.result.Detail = "a link leaves: rtly/tests/0/rattle+/bazel/run_tests.sh"

	for target, want := range map[string]bool{installed: false, other: true} {
		_ = os.Remove(external) //nolint:errcheck // the last target

		err := os.Symlink(target, external)
		if err != nil {
			t.Fatal(err)
		}

		out := rtlyIn(rig.fake(fakeTester(ctx, exitOK, "", &argv)), t, exitCannotRun, cmdTest)
		if strings.Contains(out, "set RATTLE_HOME") != want {
			t.Errorf("%s: %s", target, out)
		}
	}
}

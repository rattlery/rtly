package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestOwnProjectStartsOnlyWhatTheBuildMade(t *testing.T) { //nolint:paralleltest // t.Chdir
	ctx, started := ownProgram(t)
	put(t, filepath.Join("bazel-bin", ownApp), "shipped with the clone")

	execRoot := t.TempDir()
	made := filepath.Join(execRoot, "bazel-out", "bin", ownApp)
	fake := fakeOf(ctx, t)
	query := fake.query
	makes := true

	fake.build = func(context.Context, string, ...string) error {
		if makes {
			put(t, made, "new")
		}

		return nil
	}
	fake.query = func(ctx context.Context, root string, args ...string) ([]byte, error) {
		switch args[0] {
		case cacheInfo:
			return []byte(execRoot + "\n"), nil
		case "cquery":
			return []byte("bazel-out/bin/" + ownApp + "\n"), nil
		default:
			return query(ctx, root, args...)
		}
	}
	ctx = context.WithValue(ctx, builderKey{}, fake)

	rtlyIn(ctx, t, exitOK, cmdRun)

	if *started != made {
		t.Fatal(*started)
	}

	has(t, rtlyIn(ctx, t, exitOK, cmdBuild), "Built "+made)

	err := os.Remove(made)
	if err != nil {
		t.Fatal(err)
	}

	makes, *started = false, ""

	lacks(t, rtlyIn(ctx, t, exitOK, cmdBuild), "Built ")
	has(t, rtlyIn(ctx, t, exitRefused, cmdRun), "no file for //:"+ownApp)

	if *started != "" {
		t.Fatal(*started)
	}
}

package claims_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

const aSource = "a/src/lib.rt"

func TestALibraryLeftOutOverASettingIsStillBuilt(t *testing.T) {
	t.Parallel()

	base := tree(t, map[string]string{
		moduleBazel:  override,
		rattleBinary: compiler,
		aBuild:       rulesLoad + "rattle_library(name = \"a\", tags = [\"#1\"], proves_on_build = False)\n",
		aSource:      source,
	})
	dir := filepath.Join(base, "a")

	var calls []string

	got, err := claims.GatherBazel(t.Context(), dir,
		func(_ context.Context, _ string, args ...string) error {
			calls = append(calls, strings.Join(args, " "))

			return nil
		})
	if err != nil || strings.Join(calls, "|") != "build //a:a" ||
		!strings.Contains(string(got.Claims), `"properties":[]`) {
		t.Fatalf("%v, calls %v, warnings %q, claims %s", err, calls, got.Warnings, got.Claims)
	}

	_, err = claims.GatherBazel(t.Context(), dir,
		func(context.Context, string, ...string) error { return errBoom })
	if !errors.Is(err, errBoom) {
		t.Fatalf("a library that does not compile: %v", err)
	}
}

//
//nolint:nonamedreturns // names document three results
func unbuiltProject(
	t *testing.T, rules string,
) (dir string, calls *[]string, run claims.Runner) {
	t.Helper()

	base := tree(t, map[string]string{
		moduleBazel: override, rattleBinary: compiler, aBuild: rulesLoad + rules, aSource: source,
	})

	calls = &[]string{}

	return filepath.Join(
			base,
			"a",
		), calls, func(_ context.Context, _ string, args ...string) error {
			*calls = append(*calls, strings.Join(args, " "))

			return nil
		}
}

func TestALibraryWithNoPlainNameIsNotPublishedUnbuilt(t *testing.T) {
	t.Parallel()

	const setting = ", rustc_flags = [\"x\"])\n"

	for name, rules := range map[string]string{
		"variable": "N = \"a\"\nrattle_library(name = N" + setting,
		"joined":   "rattle_library(name = \"a\" + \"b\"" + setting,
		"one of two": "N = \"b\"\nrattle_library(name = \"a\"" + setting +
			"rattle_library(name = N" + setting,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir, calls, run := unbuiltProject(t, rules)

			_, err := claims.GatherBazel(t.Context(), dir, run)
			if !errors.Is(err, claims.ErrRefused) || len(*calls) != 0 {
				t.Fatalf("%v, calls %v", err, *calls)
			}
		})
	}
}

func TestEveryLibraryLeftOutOverASettingIsBuilt(t *testing.T) {
	t.Parallel()

	dir, calls, run := unbuiltProject(t, "rattle_library(name = \"a\", rustc_flags = [\"x\"])\n"+
		"rattle_library(name = \"b\", rustc_flags = [\"x\"])\n")

	_, err := claims.GatherBazel(t.Context(), dir, run)
	if err != nil || strings.Join(*calls, "|") != "build //a:a //a:b" {
		t.Fatalf("%v, calls %v", err, *calls)
	}
}

func TestAnUnsupportedLibraryBesideAGoodOneIsNotBuilt(t *testing.T) {
	t.Parallel()

	dir, calls, run := unbuiltProject(t, "rattle_library(name = \"a\")\n"+
		"rattle_library(name = \"b\", rustc_flags = [\"x\"])\n")

	got, err := claims.GatherBazel(t.Context(), dir, run)
	if err != nil || len(*calls) != 1 || strings.Contains((*calls)[0], "//a:b") ||
		len(got.Warnings) == 0 {
		t.Fatalf("%v, calls %v, warnings %q", err, *calls, got.Warnings)
	}
}

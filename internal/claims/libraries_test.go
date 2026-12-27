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

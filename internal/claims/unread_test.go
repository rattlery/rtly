package claims_test

import (
	"context"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestGatherBazelNamesTheRootLineCoreCannotRead(t *testing.T) {
	t.Parallel()

	files := map[string]string{
		moduleBazel:  override,
		rattleBinary: compiler,
		"BUILD.bazel": "[\n    alias(\n        name = name,\n        actual = \"//library/\" + name,\n    )\n" +
			"    for name in [\n        \"a\",\n    ]\n]\n",
		"library/a/BUILD.bazel": "rattle_library(name = \"a\", proved = False)\n",
		"tpl/MODULE.bazel":      "module(name = \"tpl\")\n",
		"tpl/BUILD.bazel":       "rattle_library(\n    name = \"bot\",\n    proved = False,\n)\n",
	}

	_, err := claims.GatherBazel(t.Context(), tree(t, files),
		func(context.Context, string, ...string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "BUILD line 1: it has a statement") {
		t.Error(err)
	}
}

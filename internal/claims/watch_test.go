package claims_test

import (
	"context"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

//nolint:paralleltest // t.Setenv
func TestAWatchedBuildIsHeard(t *testing.T) {
	fakeBazel(t, "0")

	var said, asked string

	ctx := claims.Watching(context.Background(), &claims.Watch{
		Flags: []string{"--keep_going"},
		Said: func(args []string, out string) {
			said, asked = out, strings.Join(args, " ")
		},
	})

	err := claims.ExecBazel(ctx, t.TempDir(), "build", "//...")
	if err != nil || !strings.Contains(said, "FAILED") || asked != "build //..." {
		t.Fatal(err, said, asked)
	}
}

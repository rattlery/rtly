package claims_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestFirstErrorTakesOneGoalAndItsFile(t *testing.T) {
	t.Parallel()

	const want = "error: `f` has goals that proofs/ doesn't answer\n --> src/lib.rt:1:4\n    goal returns, line 1"

	got := claims.FirstError("INFO: x\r\n" + want + "\r\n\r\nfound 1 error\r\n")
	if got != want || claims.FirstError("ERROR: no such target\n") != "" {
		t.Fatalf("%q", got)
	}
}

func TestFirstErrorKeepsTheFailedTarget(t *testing.T) {
	t.Parallel()

	const line = "ERROR: /x/b/BUILD.bazel:1:1: Compiling Rust rlib b failed: (from target //b:b)"

	got := claims.FirstError("ERROR: an older line\n" + line + "\nerror[E0308]: mismatched types\n")
	if got != line+"\nerror[E0308]: mismatched types" {
		t.Fatalf("%q", got)
	}
}

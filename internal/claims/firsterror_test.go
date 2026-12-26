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

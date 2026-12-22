package claims_test

import (
	"context"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestPublishWithoutBazelNamesBazelisk(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	err := claims.ExecBazel(context.Background(), t.TempDir(), "build")
	if err == nil || !strings.Contains(err.Error(), "Install Bazelisk") {
		t.Fatalf("got %v", err)
	}
}

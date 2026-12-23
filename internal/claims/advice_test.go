package claims_test

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestToolchainInstallIsNamedOnlyWhereItRuns(t *testing.T) {
	t.Parallel()

	want := claims.InstallByHand
	if got := claims.AdviceFor("linux", "amd64", want); got != want {
		t.Errorf("linux/amd64: %q", got)
	}

	for _, host := range []string{"windows/amd64", "linux/arm64", "darwin/arm64"} {
		goos, goarch, _ := strings.Cut(host, "/")

		got := claims.AdviceFor(goos, goarch, want)
		if strings.Contains(got, "toolchain install") || !strings.Contains(got, "rtly init --ci") {
			t.Errorf("%s: %q", host, got)
		}
	}
}

package claims

import (
	"strings"
	"testing"
)

func TestToolchainInstallIsNamedOnlyWhereItRuns(t *testing.T) {
	t.Parallel()

	if got := installAdvice("linux", "amd64", installByHand); got != installByHand {
		t.Errorf("linux/amd64: %q", got)
	}

	for _, host := range [][2]string{{"windows", "amd64"}, {"linux", "arm64"}, {"darwin", "arm64"}} {
		got := installAdvice(host[0], host[1], installByHand)
		if strings.Contains(got, "toolchain install") || !strings.Contains(got, "rtly init --ci") {
			t.Errorf("%v: %q", host, got)
		}
	}
}

package lsp

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/agent"
)

func TestOnlyYourOwnCompilerIsOfferedNoInstall(t *testing.T) {
	t.Setenv(agent.LocalCompilerEnv, "1")

	for _, said := range []string{noTools(noCheckTools, "."), noTools(noRunTools, ".")} {
		if strings.Contains(said, "toolchain install") ||
			!strings.Contains(said, "set RATTLE_HOME") {
			t.Fatal(said)
		}
	}
}

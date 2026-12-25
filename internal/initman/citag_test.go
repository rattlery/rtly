package initman_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestCITagCheckComparesTheTagWithTheManifest(t *testing.T) {
	t.Parallel()

	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no shell")
	}

	dir := t.TempDir()
	put(t, dir, "rattlery.json", `{"deps":[{"version":"9.9.9"}],"name":"a/b","version":"1.2.0"}`)

	raw := initman.GitLabTemplate("9.8.7")
	_, block, _ := strings.Cut(raw, "- |\n")
	script, _, found := strings.Cut(block, "\n    - ")

	if !found {
		t.Fatalf("no tag check:\n%s", raw)
	}

	script = strings.ReplaceAll(script, "$[[ inputs.prefix ]]", "")

	for tag, passes := range map[string]bool{"v1.2.0": true, "1.2.0": true, "": true, "v0.2.0": false} {
		cmd := exec.CommandContext( //nolint:gosec // our own script
			t.Context(),
			shell,
			"-c",
			script,
		)
		cmd.Dir = dir

		cmd.Env = append(os.Environ(), "CI_COMMIT_TAG="+tag)

		out, runErr := cmd.CombinedOutput()
		if (runErr == nil) != passes {
			t.Errorf("tag %q: %v: %s", tag, runErr, out)
		}
	}

	put(t, dir, "rattlery.json", "{\r\n  \"version\": \"1.2.0\",\r\n  \"deps\": [\r\n    {\r\n"+
		"      \"manifest\": \"x\",\r\n      \"version\": \"9.9.9\"\r\n    }\r\n  ]\r\n}\r\n")

	cmd := exec.CommandContext(t.Context(), shell, "-c", script) //nolint:gosec // our own script
	cmd.Dir = dir

	cmd.Env = append(os.Environ(), "CI_COMMIT_TAG=v1.2.0")

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Errorf("reformatted manifest: %v: %s", err, out)
	}
}

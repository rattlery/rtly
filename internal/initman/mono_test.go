package initman_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestSubfolderGetsItsOwnNameAndWorkflow(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, "packages", "my_lib")

	err := os.MkdirAll(dir, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{gitInit, "-q"},
		{gitRemote, gitAdd, gitOrigin, "https://github.com/acme/mono.git"},
	} {
		//nolint:gosec // fixed git calls
		out, gitErr := exec.CommandContext(t.Context(), "git", append([]string{"-C", root}, args...)...).
			CombinedOutput()
		if gitErr != nil {
			t.Fatalf("git: %v: %s", gitErr, out)
		}
	}

	opts := options()
	opts.Name = ""

	_ = initman.Infer(t.Context(), dir, opts) //nolint:errcheck // only the name matters here

	if opts.Name != "github.com/acme/my-lib" || initman.TagPrefix(dir) != "my-lib-" ||
		initman.TagPrefix(root) != "" {
		t.Errorf("name %q, prefix %q", opts.Name, initman.TagPrefix(dir))
	}

	for host, want := range map[string][]string{
		githubHost: {`tags: ["my-lib-v*", "my-lib-[0-9]*"]`, `tag="${REF#my-lib-}"`, `working-directory: "packages/my_lib"`},
		gitlabHost: {"job: publish-my-lib\n", "prefix: my-lib-\n", `folder: "packages/my_lib"`},
	} {
		writesAtTheRoot(t, dir, host, want)
	}
}

func TestSubfolderWithoutASlugTakesPlainTags(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, "packages", "пакет")

	err := os.MkdirAll(dir, 0o750)
	if err != nil {
		t.Fatal(err)
	}

	//nolint:gosec // a fixed git call
	out, err := exec.CommandContext(t.Context(), "git", "-C", root, gitInit, "-q").CombinedOutput()
	if err != nil {
		t.Fatalf("git: %v: %s", err, out)
	}

	for host, want := range map[string][]string{
		githubHost: {`tags: ["v*", "[0-9]*"]`, `tag="${REF#}"`},
		gitlabHost: {`folder: "packages/пакет"`, "integrity:"},
	} {
		writesAtTheRoot(t, dir, host, want)
	}

	raw, err := os.ReadFile(filepath.Join(root, ".gitlab-ci.yml")) //nolint:gosec // a temp folder
	if err != nil || strings.Contains(string(raw), "prefix:") {
		t.Errorf("gitlab sets a prefix: %v\n%s", err, raw)
	}
}

func writesAtTheRoot(t *testing.T, dir, host string, want []string) {
	t.Helper()

	rel, writeErr := initman.WriteCI(dir, host, "9.8.7")
	if writeErr != nil || !strings.HasPrefix(filepath.ToSlash(rel), "../../") {
		t.Fatalf("%s: %q %v", host, rel, writeErr)
	}

	body, readErr := os.ReadFile(filepath.Join(dir, rel)) //nolint:gosec // a temp folder
	if readErr != nil {
		t.Fatal(readErr)
	}

	for _, part := range want {
		if !strings.Contains(string(body), part) {
			t.Errorf("%s: missing %q in\n%s", host, part, body)
		}
	}
}

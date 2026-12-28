package initman_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

func TestSubfoldersWithoutASlugGetTagsAndJobsOfTheirOwn(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	first := filepath.Join(root, "packages", "пакет")
	second := filepath.Join(root, "packages", "другой")

	//nolint:gosec // a fixed git call
	out, err := exec.CommandContext(t.Context(), "git", "-C", root, gitInit, "-q").CombinedOutput()
	if err != nil {
		t.Fatalf("git: %v: %s", err, out)
	}

	for _, dir := range []string{first, second} {
		err = os.MkdirAll(dir, 0o750)
		if err != nil {
			t.Fatal(err)
		}

		put(t, dir, "rattlery.json", `{"name":"a/b","version":"0.1.0"}`)

		prefix := initman.TagPrefix(dir)
		if !regexp.MustCompile(`^folder-[0-9a-f]{8}-$`).MatchString(prefix) {
			t.Fatalf("prefix %q", prefix)
		}

		writesAtTheRoot(t, dir, githubHost, []string{
			`tags: ["` + prefix + `v*", "` + prefix + `[0-9]*"]`, "name: publish folder-",
		})

		if tag := initman.CITag(dir); tag != prefix+"v0.1.0" {
			t.Errorf("tag %q", tag)
		}
	}

	writesAtTheRoot(t, first, gitlabHost, []string{
		"job: publish-folder-", "prefix: " + initman.TagPrefix(first) + "\n",
	})

	// The second folder's GitLab include is for the user to add to the first one's file.
	_, err = initman.WriteCI(second, gitlabHost, "9.8.7")
	if !errors.Is(err, initman.ErrCIAddJob) ||
		!strings.Contains(err.Error(), "prefix: "+initman.TagPrefix(second)) {
		t.Errorf("second folder on GitLab: %v", err)
	}

	if initman.TagPrefix(first) == initman.TagPrefix(second) || initman.FolderSlug(first) != "" {
		t.Error("the folders share a prefix, or a name came from the prefix")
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

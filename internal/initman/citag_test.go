package initman_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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

const tagNext = `. Nothing was published."
            echo "Delete this tag, run rtly bump <version>, commit and push the new tag."`

func TestTagMismatchSaysWhatToDoFromTheNextRelease(t *testing.T) {
	t.Parallel()

	line := `echo "tag $REF but rattlery.json says $version` + strings.Replace(
		tagNext,
		"\n    ",
		"\n",
		1,
	)

	if !strings.Contains(initman.GitLabTemplate("0.19.0"), line) {
		t.Error("0.19.0 does not say what to do")
	}

	if strings.Contains(initman.GitLabTemplate("0.18.0"), "Nothing was published") {
		t.Error("0.18.0 changed, so its pin no longer fits the hub's copy")
	}
}

func TestWriteCIUpdatesAWorkflowWithTheShortTagMessage(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	target, err := initman.CIFile(dir, "github")
	if err != nil {
		t.Fatal(err)
	}

	rel := target.File

	_, err = initman.WriteCI(dir, "github", "9.8.7")
	if err != nil {
		t.Fatal(err)
	}

	fresh := read(t, filepath.Join(dir, rel))
	put(t, dir, rel, looseFilter(strings.Replace(withoutFreeDisk(fresh), tagNext, `"`, 1)))

	_, err = initman.WriteCI(dir, "github", "9.8.7")
	if err != nil || read(t, filepath.Join(dir, rel)) != fresh {
		t.Fatalf("not updated: %v", err)
	}
}

func withoutFreeDisk(workflow string) string {
	return strings.Replace(workflow, "\n          free-disk: true", "", 1)
}

func looseFilter(workflow string) string {
	return strings.Replace(workflow,
		`"v[0-9]+.[0-9]+.[0-9]+*", "[0-9]+.[0-9]+.[0-9]+*"`, `"v*", "[0-9]*"`, 1)
}

func TestTheRootFilterLeavesFolderTagsAlone(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	rel, err := initman.WriteCI(dir, githubHost, "9.8.7")
	if err != nil {
		t.Fatal(err)
	}

	_, line, _ := strings.Cut(read(t, filepath.Join(dir, rel)), "tags: [")
	line, _, _ = strings.Cut(line, "]\n")

	var filters []*regexp.Regexp

	// In a GitHub tag filter a dot is a dot, + repeats and * is any run without a slash.
	for filter := range strings.SplitSeq(line, ", ") {
		glob := strings.NewReplacer(".", `\.`, "*", "[^/]*").Replace(strings.Trim(filter, `"`))
		filters = append(filters, regexp.MustCompile("^"+glob+"$"))
	}

	_, rule, _ := strings.Cut(initman.GitLabTemplate("9.8.7"), "$CI_COMMIT_TAG =~ /")
	rule, _, _ = strings.Cut(rule, "/\n")
	gitlab := regexp.MustCompile(strings.Replace(rule, "$[[ inputs.prefix ]]", "", 1))

	for tag, want := range map[string]bool{
		"v1.2.3": true, "1.2.3": true, "v1.2.3-rc.1": true, "10.20.30": true,
		"vector-v1.0.0": false, "v2-lib-v1.0.0": false, "3d-v1.0.0": false,
	} {
		github := slices.ContainsFunc(filters, func(filter *regexp.Regexp) bool {
			return filter.MatchString(tag)
		})
		if github != want || gitlab.MatchString(tag) != want {
			t.Errorf("%s: github %t, gitlab %t", tag, github, gitlab.MatchString(tag))
		}
	}
}

package bazel_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

const moduleBazel = "MODULE.bazel"

func TestRemoveAndIgnoreKeepCRLF(t *testing.T) {
	t.Parallel()

	dir := tree(t, map[string]string{
		moduleBazel:     "module(name = \"a\")\r\nbazel_dep(name = \"rtly_acme_lib\")\r\nx = 1\r\n",
		".bazelignore":  "old\r\n",
		".rtly/present": "",
	})

	err := bazel.Remove(dir, "acme/lib")
	if err != nil {
		t.Fatal(err)
	}

	_, err = bazel.Ignore(dir, ".rtly")
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{
		moduleBazel:    "module(name = \"a\")\r\nx = 1\r\n",
		".bazelignore": "old\r\n.rtly\r\n",
	} {
		got, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // a test folder
		if err != nil || strings.Compare(string(got), want) != 0 {
			t.Errorf("%s: %q %v", name, got, err)
		}
	}
}

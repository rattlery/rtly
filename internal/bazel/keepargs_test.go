package bazel_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

func TestUpdateChangesTheVersionOnly(t *testing.T) {
	t.Parallel()

	const head = `bazel_dep(name = "rtly_github.com_acme_leaf"`

	for name, test := range map[string]struct{ before, after string }{
		"none": {
			head + `, repo_name = "myleaf")`,
			head + `, version = "1.0.0", repo_name = "myleaf")`,
		},
		"lines": {
			head + ",\n    dev_dependency = True,\n)",
			head + ", version = \"1.0.0\",\n    dev_dependency = True,\n)",
		},
		"a variable": {
			head + `, version = V, repo_name = "myleaf")`,
			head + `, version = "1.0.0", repo_name = "myleaf")`,
		},
		"a level": {
			head + `, max_compatibility_level = 2, version = "0.1.0")`,
			head + `, max_compatibility_level = 2, version = "1.0.0")`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			path := filepath.Join(dir, "MODULE.bazel")

			err := os.WriteFile(path, []byte(test.before+"\n"), 0o600)
			if err != nil {
				t.Fatal(err)
			}

			err = bazel.Update(dir, "github.com/acme/leaf", "1.0.0")
			if err != nil {
				t.Fatal(err)
			}

			got, err := os.ReadFile(path) //nolint:gosec // the test folder
			if err != nil {
				t.Fatal(err)
			}

			if string(got) != test.after+"\n" {
				t.Errorf("got %q, want %q", got, test.after+"\n")
			}
		})
	}
}

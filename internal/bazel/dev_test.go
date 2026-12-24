package bazel_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/bazel"
)

func TestSetDevKeepsTheRestOfTheCall(t *testing.T) {
	t.Parallel()

	const (
		plain = "bazel_dep(\n    name = \"rtly_acme_widgets\",\n    version = \"1.0.0\", # keep\n)\n"
		dev   = "bazel_dep(\n    name = \"rtly_acme_widgets\",\n    version = \"1.0.0\", " +
			"dev_dependency = True, # keep\n)\n"
	)

	dir := t.TempDir()
	path := filepath.Join(dir, "MODULE.bazel")

	err := os.WriteFile(path, []byte(plain), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	for _, step := range []struct {
		want string
		dev  bool
	}{{dev, true}, {plain, false}} {
		changed, err := bazel.SetDev(dir, "acme/widgets", step.dev)
		got, readErr := os.ReadFile(path) //nolint:gosec // a test path

		if err != nil || readErr != nil || !changed || string(got) != step.want {
			t.Fatalf("%v %v %v %q", changed, err, readErr, got)
		}
	}
}

func TestSetDevChangesTheLineThatIsThere(t *testing.T) {
	t.Parallel()

	for _, line := range []string{
		"bazel_dep(name = \"rtly_acme_widgets\", version = \"1.0.0\", dev_dependency = D)\n",
		"bazel_dep(name = 'rtly_acme_widgets', version = '1.0.0')\n",
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "MODULE.bazel")

		err := os.WriteFile(path, []byte(line), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		err = bazel.Add(dir, "acme/widgets", "1.0.0")
		if err != nil {
			t.Fatal(err)
		}

		got := setDevAndRead(t, dir, true)
		if strings.Count(got, "bazel_dep(") != 1 || strings.Count(got, "dev_dependency") != 1 ||
			!strings.Contains(got, "dev_dependency = True)") {
			t.Fatalf("%q", got)
		}

		got = setDevAndRead(t, dir, false)
		if strings.Contains(got, "dev_dependency") {
			t.Fatalf("%q", got)
		}
	}
}

func setDevAndRead(t *testing.T, dir string, dev bool) string {
	t.Helper()

	_, err := bazel.SetDev(dir, "acme/widgets", dev)
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "MODULE.bazel")) //nolint:gosec // a test path
	if err != nil {
		t.Fatal(err)
	}

	return string(got)
}

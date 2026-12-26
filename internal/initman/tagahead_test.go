package initman_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/pack"
)

func TestTagAheadOfAGuessedVersion(t *testing.T) {
	t.Parallel()

	for tag, want := range map[string]string{
		"v0.1.0-preview.1": "",
		"v0.2.0-preview.1": "v0.2.0-preview.1",
		"v0.2.1":           "v0.2.1",
		"v0.1.0":           "",
		"v0.0.9":           "",
	} {
		dir := t.TempDir()

		for _, args := range [][]string{
			{gitInit, "-q"},
			{
				"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false",
				"commit", "-qm", "x", "--allow-empty",
			},
			{"update-ref", "refs/tags/" + tag, "HEAD"},
		} {
			_, err := pack.Git(t.Context(), dir, args...)
			if err != nil {
				t.Fatal(args, err)
			}
		}

		if got := initman.TagAhead(t.Context(), dir, "0.1.0"); got != want {
			t.Errorf("%s: %q, want %q", tag, got, want)
		}
	}
}

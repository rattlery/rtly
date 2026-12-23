package claims_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestForForkTakesOnlySureMarks(t *testing.T) {
	t.Parallel()

	const override = `git_override(module_name = "rattle",
	remote = "https://github.com/rattle-foundation/rattle.git", commit = "57318d6")`

	for _, row := range []struct {
		name, file, text string
		want             bool
	}{
		{"manifest", "Rattle.json", `{"name":"a","crates":["a"]}`, true},
		{"other json", "Rattle.json", `{"name":"a"}`, false},
		{"override", moduleBazel, override, true},
		{"comment", moduleBazel, "# see https://github.com/rattle-foundation/rattle\n", false},
		{"upstream", moduleBazel, `git_override(module_name = "rattle",
	remote = "https://github.com/anthropics/rattle.git")`, false},
	} {
		dir := tree(t, map[string]string{row.file: row.text})
		if got := claims.ForFork(dir); got != row.want {
			t.Errorf("%s: got %v", row.name, got)
		}
	}
}

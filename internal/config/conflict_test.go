package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/config"
)

func TestAMergeConflictIsNamedByLine(t *testing.T) {
	t.Parallel()

	for text, line := range map[string]string{
		"<<<<<<< HEAD\nmin_tier = \"signed\"\n": "line 1",
		"# a\n=======\n":                        "line 2",
		"\r\n\r\n>>>>>>> other\r\n":             "line 3",
	} {
		dir := t.TempDir()

		err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(text), 0o600)
		if err != nil {
			t.Fatal(err)
		}

		_, err = config.Load(dir)
		if err == nil || !strings.Contains(err.Error(), line+" is a merge conflict marker") {
			t.Errorf("%q: %v", text, err)
		}
	}
}

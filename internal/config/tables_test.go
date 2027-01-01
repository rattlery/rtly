package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/config"
)

func TestTablesAreReadAndLeftInPlace(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, config.FileName)
	tables := "[lint]\nunsafe = \"off\"\n\n[promises]\nwords = [\n  \"one\",\n]\n"

	err := os.WriteFile(path, []byte("min_tier = \"proved\"\n"+tables), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = config.SetToolchain(dir, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}

	got, err := config.Load(dir)
	if err != nil || got.Toolchain != "1.2.3" || got.MinTier != "proved" {
		t.Fatal(got, err)
	}

	data, err := os.ReadFile(path) //nolint:gosec // a test path
	if err != nil || !strings.HasSuffix(string(data), "toolchain = \"1.2.3\"\n"+tables) {
		t.Fatal(string(data), err)
	}

	want := []string{
		"rtly.toml: unknown key \"unsafe\" in [lint], so it is ignored",
		"rtly.toml: unknown key \"words\" in [promises], so it is ignored",
	}
	if said := config.Unknown(dir); !reflect.DeepEqual(said, want) {
		t.Error(said)
	}

	if _, problems := config.Positions(string(data)); len(problems) != 0 {
		t.Error(problems)
	}
}

func TestAValueThatTurnsNothingOffIsSaid(t *testing.T) {
	t.Parallel()

	text := "\xef\xbb\xbf[lint]\n  axiom = false # no\nopen_proof = 'off'\n[promises]\n"
	want := "axiom = false in [lint] is ignored, so the rule stays a warning: use off, hint or warning"

	got := config.IgnoredSettings(text)
	if len(got) != 1 || got[0].Message != want || text[got[0].Start:got[0].End] != "axiom = false" {
		t.Error(got)
	}
}

package config_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/rattlery/rtly/internal/config"
)

func load(t *testing.T, text string) (config.Config, error) {
	t.Helper()

	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, config.FileName), []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(dir)
	if err != nil {
		return cfg, fmt.Errorf("load: %w", err)
	}

	return cfg, nil
}

const (
	depA = "github.com/acme/a"
	depB = "github.com/acme/b"
)

func TestListOverSeveralLinesKeepsItsLayout(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, config.FileName)

	err := os.WriteFile(path, []byte("dependencies = [ # mine\n"+
		"    \"github.com/a/z@^1.0.0\", # z\n"+
		"    \"github.com/a/b\"\n"+
		"] # end\ntoolchain = \"0.1.0\"\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = config.AddDependency(dir, "github.com/a/c")
	if err != nil {
		t.Fatal(err)
	}

	err = config.RemoveDependency(dir, "github.com/a/b")
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(path) //nolint:gosec // a test path
	if err != nil {
		t.Fatal(err)
	}

	want := "dependencies = [ # mine\n    \"github.com/a/z@^1.0.0\", # z\n" +
		"    \"github.com/a/c\",\n] # end\ntoolchain = \"0.1.0\"\n"
	if string(got) != want {
		t.Fatalf("%q", got)
	}
}

func TestAddDependencyKeepsOtherSettings(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, config.FileName), []byte("cooldown_hours = 24\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{depB, depA, depB} {
		err = config.AddDependency(dir, name)
		if err != nil {
			t.Fatal(err)
		}
	}

	cfg, err := config.Load(dir)
	if err != nil || len(cfg.Dependencies) != 2 ||
		cfg.Dependencies[0] != "github.com/acme/a" {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestRemoveDependencyDropsOnlyThatName(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for _, name := range []string{depA, depB} {
		err := config.AddDependency(dir, name)
		if err != nil {
			t.Fatal(err)
		}
	}

	err := config.RemoveDependency(dir, depA)
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(dir)
	if err != nil || len(cfg.Dependencies) != 1 || cfg.Dependencies[0] != depB {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestDefaultWithoutFile(t *testing.T) {
	t.Parallel()

	cfg, err := config.Load(t.TempDir())
	if err != nil || cfg.Dependencies != nil {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestOldCooldownSettingIsIgnored(t *testing.T) {
	t.Parallel()

	for _, text := range []string{"cooldown_hours = 24 # a day\n", "cooldown_hours = soon\n"} {
		_, err := load(t, text)
		if err != nil {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestEmptyDependenciesDifferFromNoLine(t *testing.T) {
	t.Parallel()

	cfg, err := load(t, "dependencies = []\n")
	if err != nil || cfg.Dependencies == nil || len(cfg.Dependencies) != 0 {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestReadsWitnessPolicy(t *testing.T) {
	t.Parallel()

	cfg, err := load(t, "witness_keys = [\"a+b+c\", \"d+e+f\"] # two\nwitness_quorum = 1\n")
	if err != nil || len(cfg.WitnessKeys) != 2 || cfg.WitnessKeys[1] != "d+e+f" ||
		cfg.WitnessQuorum != 1 {
		t.Fatalf("%+v %v", cfg, err)
	}

	for _, text := range []string{"witness_keys = a\n", "witness_keys = [a]\n", "witness_quorum = x\n"} {
		_, err = load(t, text)
		if !errors.Is(err, config.ErrFormat) {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestRejectsBadSettings(t *testing.T) {
	t.Parallel()

	for _, text := range []string{"other = 1\n", "junk\n"} {
		_, err := load(t, text)
		if !errors.Is(err, config.ErrFormat) {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestReadsAllowedLicences(t *testing.T) {
	t.Parallel()

	cfg, err := load(
		t,
		"allowed_licenses = [\"MIT\", \"Apache-1.1+\",\n  \"GPL-2.0-only WITH Classpath-exception-2.0\",\n]\n",
	)
	if err != nil || len(cfg.AllowedLicenses) != 3 {
		t.Fatalf("%+v %v", cfg, err)
	}

	for _, entry := range []string{"mit", "MIT OR Apache-2.0", "MIT WITH ", ""} {
		_, err = load(t, "allowed_licenses = ["+strconv.Quote(entry)+"]\n")
		if !errors.Is(err, config.ErrFormat) {
			t.Errorf("%q: %v", entry, err)
		}
	}
}

func TestPinsTheToolchain(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	for _, version := range []string{"abc123", "def456-2"} {
		err := config.SetToolchain(dir, version)
		if err != nil {
			t.Fatal(err)
		}

		cfg, err := config.Load(dir)
		if err != nil || cfg.Toolchain != version {
			t.Fatalf("%+v %v", cfg, err)
		}
	}

	if config.SetToolchain(dir, "a b") == nil {
		t.Fatal("a bad version was pinned")
	}
}

func TestPinKeepsOtherSettings(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	err := os.WriteFile(filepath.Join(dir, config.FileName), []byte("cooldown_hours = 24\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	err = config.SetToolchain(dir, "abc123")
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(dir)
	if err != nil || cfg.Toolchain != "abc123" {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestMirrorIsAnHTTPSAddressOrNone(t *testing.T) {
	t.Parallel()

	for _, want := range []string{"", "https://mirror.example/files"} {
		cfg, err := load(t, "files_mirror = \""+want+"\"\n")
		if err != nil || cfg.FilesMirror == nil || *cfg.FilesMirror != want {
			t.Error(want, err)
		}
	}

	for _, text := range []string{"", "files_mirror = \"mirror.example\"\n"} {
		cfg, err := load(t, text)
		if cfg.FilesMirror != nil || (err != nil) != (text != "") {
			t.Error(text, err)
		}
	}
}

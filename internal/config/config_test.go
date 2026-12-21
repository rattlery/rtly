package config_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	depA = "acme/a"
	depB = "acme/b"
)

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
	if err != nil || cfg.CooldownHours != 24 || len(cfg.Dependencies) != 2 ||
		cfg.Dependencies[0] != "acme/a" {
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
	if err != nil || cfg.CooldownHours != 72 {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestReadsCooldown(t *testing.T) {
	t.Parallel()

	cfg, err := load(t, "# hold new versions\ncooldown_hours = 24 # a day\n")
	if err != nil || cfg.CooldownHours != 24 {
		t.Fatalf("%+v %v", cfg, err)
	}

	cfg, err = load(t, "cooldown_hours = 0\n")
	if err != nil || cfg.CooldownHours != 0 {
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

	for _, text := range []string{"cooldown_hours = -1\n", "cooldown_hours = soon\n", "other = 1\n", "junk\n"} {
		_, err := load(t, text)
		if !errors.Is(err, config.ErrFormat) {
			t.Errorf("%q: %v", text, err)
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
	if err != nil || cfg.Toolchain != "abc123" || cfg.CooldownHours != 24 {
		t.Fatalf("%+v %v", cfg, err)
	}
}

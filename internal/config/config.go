// Package config reads rtly.toml, the project's settings for rtly.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/constraint"
	"github.com/rattlery/rtly/internal/lock"
)

const (
	FileName        = "rtly.toml"
	keyRetired      = "cooldown_hours"
	keyWitnessKeys  = "witness_keys"
	keyQuorum       = "witness_quorum"
	keyMinTier      = "min_tier"
	keyRefuse       = "refuse_disputed"
	keyToolchain    = "toolchain"
	keyDependencies = "dependencies"
	filePerm        = 0o600
)

var (
	ErrFormat = errors.New("rtly.toml is malformed")

	versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

type Config struct {
	Ranges         map[string]string
	MinTier        string
	Toolchain      string
	WitnessKeys    []string
	Dependencies   []string
	WitnessQuorum  int
	RefuseDisputed bool
}

func Load(dir string) (Config, error) {
	cfg := Config{
		WitnessKeys:   nil,
		Dependencies:  nil,
		Ranges:        map[string]string{},
		WitnessQuorum: 0,
		MinTier:       "",
		Toolchain:     "",

		RefuseDisputed: false,
	}

	path := filepath.Join(dir, FileName)

	data, err := os.ReadFile(path) //nolint:gosec // the path is inside the project folder
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}

	if err != nil {
		return cfg, fmt.Errorf("read %s: %w", FileName, err)
	}

	for number, raw := range strings.Split(string(data), "\n") {
		line, _, _ := strings.Cut(raw, "#")

		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		err = cfg.set(number+1, line)
		if err != nil {
			return cfg, err
		}
	}

	return cfg, nil
}

func (c *Config) set(number int, line string) error {
	key, val, found := strings.Cut(line, "=")
	key, val = strings.TrimSpace(key), strings.TrimSpace(val)

	switch {
	case !found:
		return fmt.Errorf(
			"%w: line %d: expected key = value, such as %s = [\"github.com/acme/widgets\"]",
			ErrFormat,
			number,
			keyDependencies,
		)
	case key == keyWitnessKeys:
		return setList(number, key, val, &c.WitnessKeys)
	case key == keyDependencies:
		return c.setRanges(number, key, val)
	case key == keyMinTier:
		return c.setTier(number, val)
	case key == keyRefuse:
		return c.setRefuse(number, val)
	case key == keyToolchain:
		return c.setToolchain(number, val)
	case key == keyQuorum:
		return c.setQuorum(number, val)
	case key == keyRetired:
		return nil
	}

	return fmt.Errorf(
		"%w: line %d: unknown key %q, only %s, %s, %s, %s, %s and %s are known",
		ErrFormat, number, key, keyWitnessKeys, keyQuorum, keyMinTier, keyRefuse, keyToolchain,
		keyDependencies,
	)
}

// A dependency entry is "github.com/owner/name", or "github.com/owner/name@range".
func (c *Config) setRanges(number int, key, val string) error {
	var entries []string

	err := setList(number, key, val, &entries)
	if err != nil {
		return err
	}

	c.Dependencies = []string{}

	for _, entry := range entries {
		name, rng, ranged := strings.Cut(entry, "@")
		name = lock.Moved(name)

		if ranged {
			err = constraint.Check(rng)
			if err != nil {
				return fmt.Errorf("%w: line %d: %w", ErrFormat, number, err)
			}

			c.Ranges[name] = rng
		}

		if !slices.Contains(c.Dependencies, name) {
			c.Dependencies = append(c.Dependencies, name)
		}
	}

	return nil
}

func (c *Config) setQuorum(number int, val string) error {
	count, err := strconv.Atoi(val)
	if err != nil || count < 0 {
		return fmt.Errorf(
			"%w: line %d: %s is a whole number, 0 or more",
			ErrFormat,
			number,
			keyQuorum,
		)
	}

	c.WitnessQuorum = count

	return nil
}

func (c *Config) setTier(number int, val string) error {
	text, err := strconv.Unquote(val)
	if err != nil {
		return fmt.Errorf("%w: line %d: %s is a quoted tier name", ErrFormat, number, keyMinTier)
	}

	c.MinTier = text

	return nil
}

func (c *Config) setRefuse(number int, val string) error {
	if val != "true" && val != "false" {
		return fmt.Errorf("%w: line %d: %s is true or false", ErrFormat, number, keyRefuse)
	}

	c.RefuseDisputed = val == "true"

	return nil
}

func (c *Config) setToolchain(number int, val string) error {
	text, err := strconv.Unquote(val)
	if err != nil || !ValidVersion(text) {
		return fmt.Errorf(
			"%w: line %d: %s is a quoted release version",
			ErrFormat,
			number,
			keyToolchain,
		)
	}

	c.Toolchain = text

	return nil
}

func ValidVersion(version string) bool {
	return versionPattern.MatchString(version)
}

func SetToolchain(dir, version string) error {
	if !ValidVersion(version) {
		return fmt.Errorf("%w: %q is not a release version", ErrFormat, version)
	}

	return setLine(dir, keyToolchain, strconv.Quote(version))
}

func AddDependency(dir, name string) error {
	cfg, err := Load(dir)
	if err != nil {
		return err
	}

	if slices.Contains(cfg.Dependencies, name) {
		return nil
	}

	return setDependencies(dir, append(cfg.Dependencies, name), cfg.Ranges)
}

func RemoveDependency(dir, name string) error {
	cfg, err := Load(dir)
	if err != nil {
		return err
	}

	if !slices.Contains(cfg.Dependencies, name) {
		return nil
	}

	return setDependencies(dir, slices.DeleteFunc(cfg.Dependencies, func(item string) bool {
		return item == name
	}), cfg.Ranges)
}

// Rewrite writes the dependencies line again, with the names as Load reads them.
func Rewrite(dir string) error {
	cfg, err := Load(dir)
	if err != nil {
		return err
	}

	return setDependencies(dir, cfg.Dependencies, cfg.Ranges)
}

// SetRange limits a listed dependency to a range, or lifts the limit when rng is empty.
func SetRange(dir, name, rng string) error {
	cfg, err := Load(dir)
	if err != nil {
		return err
	}

	if cfg.Ranges[name] == rng {
		return nil
	}

	if rng == "" {
		delete(cfg.Ranges, name)
	} else {
		cfg.Ranges[name] = rng
	}

	if !slices.Contains(cfg.Dependencies, name) {
		cfg.Dependencies = append(cfg.Dependencies, name)
	}

	return setDependencies(dir, cfg.Dependencies, cfg.Ranges)
}

func setDependencies(dir string, names []string, ranges map[string]string) error {
	slices.Sort(names)

	quoted := make([]string, len(names))
	for i, item := range names {
		if rng := ranges[item]; rng != "" {
			item += "@" + rng
		}

		quoted[i] = strconv.Quote(item)
	}

	return setLine(dir, keyDependencies, "["+strings.Join(quoted, ", ")+"]")
}

func setLine(dir, key, value string) error {
	path := filepath.Join(dir, FileName)

	data, err := os.ReadFile(path) //nolint:gosec // the path is inside the project folder
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", FileName, err)
	}

	line := key + " = " + value
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	found := false

	for i, raw := range lines {
		name, _, ok := strings.Cut(raw, "=")
		if ok && strings.TrimSpace(name) == key {
			code, _, _ := strings.Cut(raw, "#")
			lines[i], found = line+raw[len(strings.TrimRight(code, " \t\r")):], true
		}
	}

	if !found {
		lines = append(lines, line)
	}

	if len(data) == 0 {
		lines = lines[1:]
	}

	err = os.WriteFile(path, //nolint:gosec // the path is inside the project folder
		[]byte(strings.Join(lines, "\n")+"\n"), filePerm)
	if err != nil {
		return fmt.Errorf("write %s: %w", FileName, err)
	}

	return nil
}

func setList(number int, key, val string, dst *[]string) error {
	inner, ok := strings.CutPrefix(val, "[")
	inner, closed := strings.CutSuffix(inner, "]")

	if !ok || !closed {
		return fmt.Errorf("%w: line %d: %s is a list on one line", ErrFormat, number, key)
	}

	for item := range strings.SplitSeq(inner, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}

		text, err := strconv.Unquote(item)
		if err != nil {
			return fmt.Errorf("%w: line %d: %s holds quoted values", ErrFormat, number, key)
		}

		*dst = append(*dst, text)
	}

	return nil
}

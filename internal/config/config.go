// Package config reads rtly.toml, the project's settings for rtly.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	FileName             = "rtly.toml"
	DefaultCooldownHours = 72
	keyCooldown          = "cooldown_hours"
)

var ErrFormat = errors.New("rtly.toml is malformed")

type Config struct {
	CooldownHours int
}

func Load(dir string) (Config, error) {
	cfg := Config{CooldownHours: DefaultCooldownHours}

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

		key, val, found := strings.Cut(line, "=")
		if !found || strings.TrimSpace(key) != keyCooldown {
			return cfg, fmt.Errorf(
				"%w: line %d: only %s is known",
				ErrFormat,
				number+1,
				keyCooldown,
			)
		}

		hours, convErr := strconv.Atoi(strings.TrimSpace(val))
		if convErr != nil || hours < 0 {
			return cfg, fmt.Errorf(
				"%w: line %d: %s is a whole number of hours, 0 or more",
				ErrFormat, number+1, keyCooldown,
			)
		}

		cfg.CooldownHours = hours
	}

	return cfg, nil
}

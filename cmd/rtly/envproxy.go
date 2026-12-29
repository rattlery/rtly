package main

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/say"
)

// hostProxy gives the user's own proxy settings, from the environment and Docker's config.
func hostProxy(engine []string) map[string]string {
	var config struct {
		Proxies map[string]map[string]string `json:"proxies"`
	}

	home, _ := os.UserHomeDir() //nolint:errcheck // no home, no config
	folder := cmp.Or(os.Getenv("DOCKER_CONFIG"), filepath.Join(home, ".docker"))

	data, err := os.ReadFile(filepath.Join(folder, "config.json")) //nolint:gosec // Docker's own
	// Only Docker's client reads this file, and a broken one gives no settings.
	if err == nil && slices.Contains(engine, "docker") && json.Unmarshal(data, &config) != nil {
		config.Proxies = nil
	}

	found := map[string]string{}

	for name, key := range map[string]string{
		"HTTP_PROXY": "httpProxy", "HTTPS_PROXY": "httpsProxy", "FTP_PROXY": "ftpProxy",
		"NO_PROXY": "noProxy", "ALL_PROXY": "allProxy",
	} {
		lower := strings.ToLower(name)

		value := cmp.Or(config.Proxies["default"][key], os.Getenv(name), os.Getenv(lower))
		if value != "" {
			found[name], found[lower] = value, value
		}
	}

	return found
}

// proxyLine says what of the user's proxy settings setup gets, or nothing.
func proxyLine(proxy map[string]string) string {
	var names []string

	secret := false

	for name, value := range proxy {
		if name == strings.ToUpper(name) {
			names = append(names, say.Clean(name))
		}

		secret = secret || strings.Contains(value, "@")
	}

	if len(names) == 0 {
		return ""
	}

	slices.Sort(names)

	line := "Setup gets your proxy settings: " + strings.Join(names, ", ") + "."
	if secret {
		line += " They hold a password, which the package's setup commands can read."
	}

	return line
}

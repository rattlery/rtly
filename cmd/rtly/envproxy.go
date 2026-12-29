package main

import (
	"cmp"
	"encoding/json"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/agent"
)

const (
	envHTTPSProxy = "HTTPS_PROXY"
	envNoProxy    = "NO_PROXY"
)

// hostProxy gives the user's own proxy settings, from the environment and Docker's config,
// and the lines that say what setup gets of them.
//
//nolint:gocritic // nonamedreturns forbids the names it asks for
func hostProxy(engine []string) (map[string]string, []string) {
	return reachableProxy(userProxy(engine), proxyLogin())
}

// proxyLogin is off unless the user turns it on. No file of a project or package can.
func proxyLogin() bool {
	config := false
	// Without a config folder, the path would be one inside the project.
	dir, err := os.UserConfigDir()
	if err == nil {
		config = userConfig(dir).proxyLogin
	}

	return agent.ProxyLogin(config)
}

func userProxy(engine []string) map[string]string {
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
		"HTTP_PROXY": "httpProxy", envHTTPSProxy: "httpsProxy", "FTP_PROXY": "ftpProxy",
		envNoProxy: "noProxy", "ALL_PROXY": "allProxy",
	} {
		value := cmp.Or(config.Proxies["default"][key], os.Getenv(name),
			os.Getenv(strings.ToLower(name)))
		if value != "" {
			found[name] = value
		}
	}

	return found
}

// reachableProxy leaves out proxies on this machine, and spells each name both ways.
//
//nolint:gocritic,revive // unnamed results, and passLogin is the user's switch
func reachableProxy(found map[string]string, passLogin bool) (map[string]string, []string) {
	var given, local []string

	proxy := map[string]string{}
	login := false

	for _, name := range slices.Sorted(maps.Keys(found)) {
		value := found[name]
		scheme, address := proxyParts(value)

		if name != envNoProxy && onThisMachine(address) {
			local = append(local, name)

			continue
		}

		if at := strings.LastIndexByte(address, '@'); name != envNoProxy && at >= 0 {
			login = true

			if !passLogin {
				value = scheme + address[at+1:]
			}
		}

		given = append(given, name)
		proxy[name], proxy[strings.ToLower(name)] = value, value
	}

	return proxy, proxyNotes(given, local, login, passLogin)
}

// proxyNotes are the lines that say what setup gets.
func proxyNotes(given, local []string, login, passLogin bool) []string {
	var lines []string

	if len(given) > 0 {
		lines = append(lines, "Setup gets your proxy settings: "+strings.Join(given, ", ")+".")
	}

	switch {
	case !login:
	case passLogin:
		lines = append(lines, "They hold a login, which the package's setup commands can read.")
	default:
		lines = append(lines, "The proxy's user and password are left out. "+agent.ProxyLoginEnv+
			"=1 passes them, as does proxy_login = true in rtly/config.toml.")
	}

	if len(local) > 0 {
		lines = append(lines, "Setup does not get "+strings.Join(local, ", ")+
			": the container cannot reach a proxy on this machine.")
	}

	return lines
}

//nolint:gocritic,revive // nonamedreturns forbids the names they ask for
func proxyParts(value string) (string, string) {
	if scheme, address, found := strings.Cut(value, "://"); found {
		return scheme + "://", address
	}

	return "", value
}

func onThisMachine(address string) bool {
	host := address[strings.LastIndexByte(address, '@')+1:]
	host, _, _ = strings.Cut(host, "/")

	name, _, err := net.SplitHostPort(host)
	if err == nil {
		host = name
	}

	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	ip := net.ParseIP(host)

	return host == "localhost" || strings.HasSuffix(host, ".localhost") ||
		ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

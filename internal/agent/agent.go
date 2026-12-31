// Package agent builds every HTTP client of rtly, so that each request names it.
package agent

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxPart  = 40
	maxWait  = 100 * time.Millisecond
	unknown  = "unknown"
	anyLinux = "linux"
	nothing  = "none"

	workstation = 1
)

var current atomic.Pointer[identity] //nolint:gochecknoglobals // one identity per run

type identity struct {
	lookup func() string
	ready  chan struct{}
	late   chan struct{}
	short  string
	full   string
	once   sync.Once
}

const NoStatsEnv = "RTLY_NO_STATS"

// Start names the run. The command is one of the program's own words, never what the user typed after it.
func Start(program, version, command string) {
	current.Store(newIdentity(program, version, command, osName))
}

func newIdentity(program, version, command string, system func() string) *identity {
	short := clean(program) + "/" + clean(strings.TrimPrefix(version, "v"))
	out := &identity{
		short: short, full: "", lookup: nil, once: sync.Once{},
		ready: make(chan struct{}), late: make(chan struct{}),
	}

	if StatsOff() {
		return out
	}

	if command == "" {
		command = nothing
	}

	before := short + " (" + clean(runtime.GOOS) + "; " + clean(runtime.GOARCH) + "; "
	after := "; ci=" + ciName(os.Getenv) + "; cmd=" + clean(command) + ")"
	out.lookup = func() string { return before + clean(system()) + after }

	return out
}

func identify() *identity {
	if current.Load() == nil {
		current.CompareAndSwap(nil, newIdentity("rtly", "dev", "", osName))
	}

	return current.Load()
}

// StatsOff tells that requests carry the version only.
func StatsOff() bool {
	return isSet(os.Getenv(NoStatsEnv)) || isSet(os.Getenv("DO_NOT_TRACK"))
}

// facts waits a moment for the system's name, once per run, and then goes on without it.
func (i *identity) facts(done <-chan struct{}) string {
	if i.lookup == nil {
		return i.short
	}

	i.once.Do(func() {
		time.AfterFunc(maxWait, func() { close(i.late) })

		go func() {
			i.full = i.lookup()
			close(i.ready)
		}()
	})

	select {
	case <-i.ready:
	case <-i.late:
	case <-done:
	}

	select {
	case <-i.ready:
		return i.full
	default:
		return i.short
	}
}

// CI tells that env is a build service's.
func CI(env func(string) string) bool { return ciName(env) != nothing }

func isSet(value string) bool {
	offWords := []string{"", "0", "false", "no", "off"}

	return !slices.Contains(offWords, strings.ToLower(strings.TrimSpace(value)))
}

// Client is an HTTP client that sends the User-Agent. A nil base is Go's default transport.
func Client(base http.RoundTripper) *http.Client {
	return &http.Client{Transport: transport{base: base}, CheckRedirect: nil, Jar: nil, Timeout: 0}
}

type transport struct{ base http.RoundTripper }

const OfflineEnv = "RTLY_OFFLINE"

var ErrOffline = errors.New("offline, so nothing was asked of")

func Offline() bool { return isSet(os.Getenv(OfflineEnv)) }

const LocalCompilerEnv = "RTLY_LOCAL_COMPILER"

// LocalCompiler tells that rtly downloads and uses no toolchain of its own.
func LocalCompiler() bool { return isSet(os.Getenv(LocalCompilerEnv)) }

const DownloadCompilerEnv = "RTLY_DOWNLOAD_COMPILER"

// DownloadCompiler tells that this run may download Rattlery's toolchain.
func DownloadCompiler() bool { return isSet(os.Getenv(DownloadCompilerEnv)) }

// ProxyLoginEnv set to 1 gives setup the user and password of the user's proxy.
const ProxyLoginEnv = "RTLY_PROXY_LOGIN"

// ProxyLogin takes the variable when it says something, and else the user's config file.
func ProxyLogin(fromFile bool) bool {
	value := os.Getenv(ProxyLoginEnv)
	if value == "" {
		return fromFile
	}

	return isSet(value)
}

// RoundTrip decides on every hop, so a redirect away from our hosts gets the version only.
func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if Offline() {
		return nil, fmt.Errorf("%w %s", ErrOffline, req.URL.Host)
	}

	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}

	req = req.Clone(req.Context())

	switch strings.ToLower(req.URL.Hostname()) {
	case "api.rattlery.dev", "files.rattlery.com", "rattlery.dev":
		run := identify()
		req.Header.Set("User-Agent", withEditor(run.facts(req.Context().Done()), run.short))
	default:
		req.Header.Set("User-Agent", identify().short)
	}

	return base.RoundTrip(req) //nolint:wrapcheck // a transport hands on the error as it is
}

// AI tells that a coding agent runs this, going by the variables agents set.
func AI(env func(string) string) bool {
	names := []string{
		"CLAUDECODE", "AI_AGENT", "CURSOR_AGENT", "GEMINI_CLI", "CODEX_SANDBOX", "CODEX_THREAD_ID",
	}

	return slices.ContainsFunc(names, func(name string) bool { return isSet(env(name)) })
}

func ciName(env func(string) string) string {
	switch {
	case isSet(env("GITHUB_ACTIONS")):
		return "github"
	case isSet(env("GITLAB_CI")):
		return "gitlab"
	case isSet(env("CIRCLECI")):
		return "circleci"
	case isSet(env("BUILDKITE")):
		return "buildkite"
	case isSet(env("TF_BUILD")):
		return "azure"
	case isSet(env("JENKINS_URL")):
		return "jenkins"
	case isSet(env("CI")):
		return "other"
	default:
		return nothing
	}
}

func clean(part string) string {
	part = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("._ -", r) {
			return r
		}

		return '-'
	}, strings.ToLower(part))

	part = strings.TrimSpace(part[:min(len(part), maxPart)])
	if part == "" {
		return unknown
	}

	return part
}

// linuxName names well-known distributions only, since a custom image may put anything in the file.
func linuxName(release string) string {
	values := map[string]string{}

	for line := range strings.Lines(release) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		values[key] = strings.ToLower(strings.Trim(value, "\"' "))
	}

	name := values["ID"]
	if strings.HasPrefix(name, "opensuse-") {
		name = "opensuse"
	}

	if !slices.Contains([]string{
		"almalinux", "alpine", "amzn", "arch", "centos", "debian", "fedora", "gentoo", "kali",
		"linuxmint", "manjaro", "nixos", "opensuse", "pop", "raspbian", "rhel", "rocky", "sles",
		"ubuntu", "void",
	}, name) {
		return anyLinux
	}

	if !regexp.MustCompile(`^\d+(\.\d+)*$`).MatchString(values["VERSION_ID"]) {
		return name
	}

	return name + " " + values["VERSION_ID"]
}

// windowsName tells a server from a desktop, since both report version 10.0 and share build numbers.
func windowsName(major, build uint32, product byte) string {
	number := strconv.FormatUint(uint64(build), 10)

	if product != workstation {
		years := map[uint32]string{14393: "2016", 17763: "2019", 20348: "2022", 26100: "2025"}
		if year, found := years[build]; found {
			number = year
		}

		return "windows server " + number
	}

	const firstWindows11 = 22000
	if major == 10 && build >= firstWindows11 {
		major = 11
	}

	return "windows " + strconv.FormatUint(uint64(major), 10)
}

func macName(plist string) string {
	_, after, _ := strings.Cut(plist, "<key>ProductVersion</key>")
	_, after, _ = strings.Cut(after, "<string>")
	version, _, found := strings.Cut(after, "</string>")

	if !found {
		return unknown
	}

	major, _, _ := strings.Cut(version, ".")

	return "macos " + major
}

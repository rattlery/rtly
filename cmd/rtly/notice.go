package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	u16 "unicode/utf16"

	"github.com/BurntSushi/toml"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/progress"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/selfupdate"
)

const (
	noNoticeEnv  = "RTLY_NO_UPDATE_NOTIFIER"
	noticeEvery  = 24 * time.Hour
	noticeBudget = 2 * time.Second
	noticeDir    = "rtly"
	devVersion   = "dev"
)

type notice struct {
	now       time.Time
	env       func(string) string
	configDir string
	cacheDir  string
}

func newNotice() notice {
	config, err := os.UserConfigDir()
	if err != nil {
		config = ""
	}

	cache, err := os.UserCacheDir()
	if err != nil {
		cache = ""
	}

	return notice{env: os.Getenv, configDir: config, cacheDir: cache, now: time.Now()}
}

// allowed keeps the notice away from CI, scripts and anyone who switched it off.
func (n notice) allowed(args []string, terminal bool) bool {
	switch args[0] {
	case cmdMCP,
		cmdLSP,
		cmdSelf,
		cmdSign,
		cmdClaims,
		cmdPublish,
		cmdCompletion,
		cmdHelp,
		cmdVersion:
		return false
	}

	silent := func(arg string) bool { return arg == flagJSON || arg == flagOffline || arg == flagClaims }

	return terminal && !underCI(n.env) && n.env(noNoticeEnv) == "" &&
		!slices.ContainsFunc(args, silent) && !n.switchedOff()
}

func underCI(env func(string) string) bool { return agent.CI(env) }

func (n notice) switchedOff() bool { return !userConfig(n.configDir).notices }

type userSettings struct {
	// badLocal is the fault of local_compiler, which stops a download of ours.
	badLocal         error
	faults           []error
	localCompiler    bool
	downloadCompiler bool
	notices          bool
	stats            bool
	proxyLogin       bool
}

// userConfig reads rtly/config.toml below configDir. What it cannot take keeps its default.
func userConfig(configDir string) userSettings {
	got := userSettings{
		localCompiler:    false,
		downloadCompiler: false,
		notices:          true,
		stats:            true,
		proxyLogin:       false,
		badLocal:         nil,
		faults:           nil,
	}
	path := filepath.Join(configDir, noticeDir, "config.toml")

	var keys map[string]any

	text, err := configText(path)
	if errors.Is(err, fs.ErrNotExist) {
		return got
	}

	if err == nil {
		_, err = toml.Decode(text, &keys)
	}

	if err != nil {
		got.unparsed(path, text, err)

		return got
	}

	word, quoted := keys["local_compiler"].(string)
	off := quoted && strings.EqualFold(strings.TrimSpace(word), "false")
	got.take(path, keys, "local_compiler", &got.localCompiler, !off)

	// local_compiler is read first, so a fault here is its own.
	if len(got.faults) > 0 && !off {
		got.badLocal = got.faults[0]
	}

	got.take(path, keys, "download_compiler", &got.downloadCompiler, false)
	got.take(path, keys, "notices", &got.notices, false)
	got.take(path, keys, "stats", &got.stats, false)

	// A quoted "false" still says what its writer wants.
	if word, quoted = keys["stats"].(string); quoted && offWord.MatchString(word) {
		got.stats = false
	}

	login, quoted := keys["proxy_login"].(string)
	got.take(path, keys, "proxy_login", &got.proxyLogin,
		!quoted || !strings.EqualFold(strings.TrimSpace(login), "false"))
	got.strangers(path, "", keys)

	return got
}

// configText reads the file, also as the UTF-16 that PowerShell 5.1 writes with ">".
func configText(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the user's own config file
	if err != nil {
		return "", fmt.Errorf("read: %w", err)
	}

	var order binary.ByteOrder

	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	default:
		return string(data), nil
	}

	units := make([]uint16, len(data)/2-1)
	for i := range units {
		units[i] = order.Uint16(data[2*i+2:])
	}

	return string(u16.Decode(units)), nil
}

// asksOwn finds local_compiler switched on in a file that is not TOML.
var asksOwn = regexp.MustCompile(
	`(?im)^(?:\x{feff})?[ \t]*["']?local_compiler["']?[ \t]*=[ \t]*["']?(?:true|yes|on|1)\b`,
)

var (
	offWord = regexp.MustCompile(`(?i)^\s*(?:false|no|off|0)\s*$`)
	// asksNoStats finds stats switched off in a file that is not TOML.
	asksNoStats = regexp.MustCompile(
		`(?im)^(?:\x{feff})?[ \t]*["']?stats["']?[ \t]*=[ \t]*["']?(?:false|no|off|0)\b`,
	)
)

// unparsed warns about a file that is not TOML, and still downloads nothing if it asks for that.
func (s *userSettings) unparsed(path, text string, err error) {
	s.faults = []error{fmt.Errorf("could not read %s, so rtly goes on without it: %w", path, err)}
	s.stats = !asksNoStats.MatchString(text)

	if asksOwn.MatchString(text) {
		s.badLocal = fmt.Errorf(
			"%w: %s cannot be read, so fix it and write local_compiler = true: %w",
			errSetting, path, err)
	}
}

func (s *userSettings) take(
	path string, keys map[string]any, name string, target *bool, example bool,
) {
	value, set := keys[name]
	if !set {
		return
	}

	flag, fits := value.(bool)
	if !fits {
		s.faults = append(s.faults, fmt.Errorf(
			"%w: in %s, %s must be true or false without quotes: write %s = %t",
			errSetting, path, name, name, example))

		return
	}

	*target = flag
}

// strangers warns about each key that sets nothing, such as a misspelt one.
func (s *userSettings) strangers(path, table string, keys map[string]any) {
	known := []string{"local_compiler", "download_compiler", "notices", "proxy_login", "stats"}

	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if table == "" && slices.Contains(known, key) {
			continue
		}

		if under, ok := keys[key].(map[string]any); ok && len(under) > 0 {
			s.strangers(path, table+key+".", under)

			continue
		}

		advice := "it knows " + strings.Join(
			known[:len(known)-1],
			", ",
		) + " and " + known[len(known)-1]
		if near := closest(strings.ToLower(key), known); len(near) > 0 {
			advice = "did you mean " + near[0] + "?"
			if table != "" {
				advice = "did you mean " + near[0] + " above the first [table]?"
			}
		}

		s.faults = append(s.faults, fmt.Errorf(
			"%w: in %s, %s%s sets nothing: %s", errSetting, path, table, key, advice))
	}
}

var errSetting = errors.New("bad setting")

// due records the check before it runs, so a slow or failing hub is asked once a day too.
const noticeDirPerm = 0o700

func (n notice) due() bool {
	if n.cacheDir == "" {
		return false
	}

	path := filepath.Join(n.cacheDir, noticeDir, "notice")

	info, err := os.Stat(path)
	if err == nil && n.now.Sub(info.ModTime()) < noticeEvery {
		return false
	}

	err = os.MkdirAll(filepath.Dir(path), noticeDirPerm)
	if err == nil {
		err = os.WriteFile(path, nil, lockPerm)
	}

	return err == nil && os.Chtimes(path, n.now, n.now) == nil
}

func packageLines(ctx context.Context, command string) []string {
	switch command {
	case cmdOutdated, cmdAudit, cmdUpdate:
		return nil
	}

	file, err := lock.Read(".")
	if err != nil || len(file.Packages) == 0 {
		return nil
	}

	client, err := fetch.New(hub.New().Base)
	if err != nil {
		return nil
	}

	client.Warnings = nil

	var lines []string

	found, err := client.Audit(ctx, file)
	if err == nil && len(found) > 0 {
		lines = append(lines, packageCount(len(found))+
			" in rtly.lock yanked, deprecated or with an advisory: rtly audit")
	}

	if newer := newerCount(ctx, client, file.Packages); newer > 0 {
		lines = append(
			lines,
			"Newer versions for "+packageCount(newer)+" in rtly.lock: rtly outdated",
		)
	}

	return lines
}

func newerCount(ctx context.Context, client *fetch.Client, packages []lock.Package) int {
	newer := 0

	for _, pkg := range packages {
		spec, parseErr := fetch.ParseSpec(pkg.Name)
		if parseErr != nil {
			continue
		}

		latest, resolveErr := client.Resolve(ctx, spec)
		if resolveErr == nil && fetch.IsNewer(latest, pkg.Version) {
			newer++
		}
	}

	return newer
}

func selfLine(ctx context.Context, current string) string {
	if current == devVersion {
		return ""
	}

	latest, err := selfupdate.Latest(ctx, releaseBase())
	if err != nil || !selfupdate.Newer(latest, current) {
		return ""
	}

	return newerText(latest, current)
}

func newerText(latest, current string) string {
	command := "rtly self update"

	path, err := os.Executable()
	if err == nil {
		command = selfupdate.UpdateCommand(path)
	}

	found := "A newer rtly is available: " + latest + " (you have " + current + "). "
	if command == "" {
		return found + "Update it the way you installed it."
	}

	return found + "Run " + command + "."
}

func sayNotice(ctx context.Context, out io.Writer, command, current string) {
	ctx, cancel := context.WithTimeout(ctx, noticeBudget)
	defer cancel()

	lines := packageLines(ctx, command)
	if line := selfLine(ctx, current); line != "" {
		lines = append(lines, line)
	}

	for _, line := range lines {
		say.Printf(out, "Note: %s\n", line)
	}
}

func announce(ctx context.Context, args []string, stdout, stderr io.Writer) {
	note := newNotice()
	terminal := progress.Terminal(stdout) && progress.Terminal(stderr)

	if !isQuiet(ctx) && !agent.Offline() && note.allowed(args, terminal) && note.due() {
		sayNotice(ctx, say.Safe(stderr), args[0], buildVersion())
	}
}

package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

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
	case cmdMCP, cmdSelf, cmdSign, cmdClaims, cmdPublish, cmdCompletion, cmdHelp, cmdVersion:
		return false
	}

	silent := func(arg string) bool { return arg == flagJSON || arg == flagOffline || arg == flagClaims }

	return terminal && !underCI(n.env) && n.env(noNoticeEnv) == "" &&
		!slices.ContainsFunc(args, silent) && !n.switchedOff()
}

func underCI(env func(string) string) bool {
	return env("CI") != "" || env("GITHUB_ACTIONS") != "" || env("GITLAB_CI") != ""
}

func (n notice) switchedOff() bool {
	data, err := os.ReadFile(filepath.Join(n.configDir, noticeDir, "config.toml"))
	if err != nil {
		return false
	}

	for line := range strings.Lines(string(data)) {
		key, value, _ := strings.Cut(line, "=")
		if strings.TrimSpace(key) == "notices" && strings.TrimSpace(value) == "false" {
			return true
		}
	}

	return false
}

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

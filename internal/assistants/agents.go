// Package assistants registers "rtly mcp" and the rtly skill in the AI coding agents of this user.
package assistants

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Home is the user whose agents are set up.
type Home struct {
	Getenv   func(string) string
	LookPath func(string) (string, error)
	Run      func(ctx context.Context, program string, args ...string) ([]byte, error)
	// Dir is the home folder and Config the folder applications keep their settings in.
	Dir, Config, GOOS string
	// Program is the path written into the configs.
	Program string
}

// ThisUser is whoever runs rtly.
func ThisUser() (Home, error) {
	dir, err := os.UserHomeDir()
	if err != nil {
		return Home{}, wrap("find the home folder", err)
	}

	config, err := os.UserConfigDir()
	if err != nil {
		return Home{}, wrap("find the configuration folder", err)
	}

	program, err := steadyProgram()
	if err != nil {
		return Home{}, wrap("find this program", err)
	}

	return Home{
		Getenv: os.Getenv, LookPath: exec.LookPath, Run: runProgram,
		Dir: dir, Config: config, GOOS: runtime.GOOS, Program: program,
	}, nil
}

// steadyProgram prefers the path on PATH to this binary, which a package manager keeps across updates.
func steadyProgram() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", wrap("find this program", err)
	}

	found, err := exec.LookPath("rtly")
	if err != nil || !filepath.IsAbs(found) {
		return self, nil //nolint:nilerr // not on PATH, so this file is what there is
	}

	mine, mineErr := os.Stat(self)
	theirs, theirsErr := os.Stat(found)

	if mineErr != nil || theirsErr != nil || !os.SameFile(mine, theirs) {
		return self, nil //nolint:nilerr // without both files this one is what there is
	}

	return found, nil
}

func runProgram(ctx context.Context, program string, args ...string) ([]byte, error) {
	//nolint:gosec // the agent's own command, found on PATH
	out, err := exec.CommandContext(ctx, program, args...).CombinedOutput()
	if err != nil {
		return out, wrap(strings.TrimSpace(string(out)), err)
	}

	return out, nil
}

// Agent is one program that runs MCP servers.
type Agent struct {
	file   func(*Home) string
	found  func(*Home) []string
	skills func(*Home) string
	ID     string
	Name   string
	// cli is the agent's own command for adding a server, used instead of editing its file.
	cli string
	// Then is what the user still has to do after an add.
	Then   string
	format format
	// also lists more files that may hold the entry, and nested another place inside each.
	also   func(*Home) []string
	nested []string
	// shared is a file of another agent, so it does not show that this one is here.
	shared bool
	// editOnly never creates the config, since a new one would hide the settings of the user.
	editOnly bool
}

// File is the user-level config that names the MCP servers of the agent.
func (a *Agent) File(h *Home) string { return a.holding(h).file(h) }

// starts reports whether an entry starts rtly mcp.
func (h *Home) starts(entry map[string]any) bool {
	program, args := launched(entry)
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(program)), ".exe")

	return (program == h.Program || name == serverName) && len(args) == 1 && args[0] == serveArg
}

// Found reports whether the agent has left a folder or its config on this machine.
func (a *Agent) Found(h *Home) bool {
	var paths []string
	if !a.shared {
		paths = []string{a.file(h)}
	}

	if a.found != nil {
		paths = append(paths, a.found(h)...)
	}

	return slices.ContainsFunc(paths, func(path string) bool {
		_, err := os.Stat(path)

		return err == nil
	})
}

// places is the agent once for each spot that may hold its entry, the one to add to first.
func (a *Agent) places(h *Home) []*Agent {
	files := []string{a.file(h)}
	if a.also != nil {
		files = append(files, a.also(h)...)
	}

	var out []*Agent

	for i, path := range files {
		if slices.Contains(files[:i], path) {
			continue
		}

		one := *a
		one.file = func(*Home) string { return path }
		out = append(out, &one)

		if a.nested != nil {
			inner := one
			inner.format.at = a.nested
			out = append(out, &inner)
		}
	}

	return out
}

// held is the agent once for each spot and name with an entry of rtly, or that cannot be read.
func (a *Agent) held(h *Home) []*Agent {
	var out []*Agent

	for _, one := range a.places(h) {
		names, err := one.names(h)
		if err != nil {
			out = append(out, one)
		}

		for _, name := range names {
			named := *one
			named.format.name = name
			out = append(out, &named)
		}
	}

	return out
}

func (a *Agent) holding(h *Home) *Agent {
	if all := a.held(h); len(all) > 0 {
		return all[0]
	}

	return a
}

// names are the entry called rtly and every other one that starts rtly mcp.
func (a *Agent) names(h *Home) ([]string, error) {
	_, doc, err := a.doc(h)
	if err != nil {
		return nil, err
	}

	all, err := a.format.entries(doc)
	if err != nil {
		return nil, err
	}

	var out []string

	for name, value := range all {
		entry, _ := value.(map[string]any) //nolint:errcheck // another type reads as absent
		if name != serverName && h.starts(entry) {
			out = append(out, name)
		}
	}

	slices.Sort(out)

	if _, ok := all[serverName]; ok {
		out = append([]string{serverName}, out...)
	}

	return out, nil
}

func (h *Home) or(variable, fallback string) string {
	if set := h.Getenv(variable); filepath.IsAbs(set) {
		return set
	}

	return fallback
}

func (h *Home) in(parts ...string) string {
	return filepath.Join(append([]string{h.Dir}, parts...)...)
}

func (h *Home) config(parts ...string) string {
	return filepath.Join(append([]string{h.Config}, parts...)...)
}

func (h *Home) xdg(parts ...string) string {
	return filepath.Join(append([]string{h.or("XDG_CONFIG_HOME", h.in(".config"))}, parts...)...)
}

// roaming is where a program keeps settings in %APPDATA% on Windows and in ~/.config elsewhere.
func (h *Home) roaming(parts ...string) string {
	if h.GOOS == goosWindows {
		return h.config(parts...)
	}

	return h.xdg(parts...)
}

func fixed(parts ...string) func(*Home) string {
	return func(h *Home) string { return h.in(parts...) }
}

func under(folder func(*Home) string, parts ...string) func(*Home) string {
	return func(h *Home) string { return filepath.Join(append([]string{folder(h)}, parts...)...) }
}

func either(variable string, parts ...string) func(*Home) string {
	return func(h *Home) string { return h.or(variable, h.in(parts...)) }
}

func only(folders ...func(*Home) string) func(*Home) []string {
	return func(h *Home) []string {
		out := make([]string, 0, len(folders))
		for _, folder := range folders {
			out = append(out, folder(h))
		}

		return out
	}
}

// plainAgent keeps its servers under mcpServers in a file of its folder.
//
//nolint:exhaustruct_v5 // only what such an agent has
func plainAgent(
	id, name string,
	folder func(*Home) string,
	parts ...string,
) *Agent {
	return &Agent{
		ID: id, Name: name, format: jsonAt(shapePlain, mcpServers),
		file: under(folder, parts...), found: only(folder),
	}
}

// claudeDesktopFolders also lists the copy a packaged app on Windows reads in place of the roaming one.
func claudeDesktopFolders(h *Home) []string {
	folders := append(make([]string, 0, 1), h.config("Claude"))
	if h.GOOS != goosWindows {
		return folders
	}

	local := h.or("LOCALAPPDATA", h.in("AppData", "Local"))

	packaged, err := filepath.Glob(
		filepath.Join(local, "Packages", "Claude_*", "LocalCache", "Roaming", "Claude"))
	if err != nil {
		return folders
	}

	return append(folders, packaged...)
}

func claudeDesktopFile(h *Home) string {
	const name = "claude_desktop_config.json"

	folders := claudeDesktopFolders(h)
	for _, folder := range folders[1:] {
		path := filepath.Join(folder, name)

		_, err := os.Stat(path)
		if err == nil {
			return path
		}
	}

	return filepath.Join(folders[0], name)
}

func gooseFolder(h *Home) string {
	if root := h.Getenv("GOOSE_PATH_ROOT"); filepath.IsAbs(root) {
		return filepath.Join(root, "config")
	}

	if h.GOOS == goosWindows {
		return h.config("Block", "goose", "config")
	}

	return h.xdg("goose")
}

func hermesFolder(h *Home) string {
	own := h.in(".hermes")
	if h.GOOS == goosWindows {
		own = filepath.Join(h.or("LOCALAPPDATA", h.in("AppData", "Local")), "hermes")
	}

	return h.or("HERMES_HOME", own)
}

// Agents is every agent rtly can set up, sorted by name.
func Agents() []*Agent {
	all := table()
	slices.SortFunc(all, func(a, b *Agent) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	return all
}

func opencodeFolder(h *Home) string { return h.or("OPENCODE_CONFIG_DIR", h.xdg("opencode")) }

func opencodeFile(h *Home) string {
	if set := h.Getenv("OPENCODE_CONFIG"); filepath.IsAbs(set) {
		return set
	}

	plain := filepath.Join(opencodeFolder(h), "opencode.json")

	_, without := os.Stat(plain)
	_, comments := os.Stat(plain + "c")

	if without != nil && comments == nil {
		return plain + "c"
	}

	return plain
}

func opencodeFiles(h *Home) []string {
	out := make([]string, 0, 4)

	for _, folder := range []string{opencodeFolder(h), h.xdg("opencode")} {
		plain := filepath.Join(folder, "opencode.json")
		out = append(out, plain, plain+"c")
	}

	return out
}

func table() []*Agent { //nolint:funlen,exhaustruct_v5 // one entry per agent, naming only what it has
	claude := either("CLAUDE_CONFIG_DIR", ".claude")
	codex := either("CODEX_HOME", ".codex")
	copilot := either("COPILOT_HOME", ".copilot")
	cline := fixed(".cline")
	kiro := either("KIRO_HOME", ".kiro")
	roo := func(h *Home) string {
		return h.config("Code", "User", "globalStorage", "rooveterinaryinc.roo-cline")
	}
	devin := func(h *Home) string { return h.roaming("devin") }
	zed := func(h *Home) string {
		if h.GOOS == goosWindows {
			return h.config("Zed")
		}

		return h.xdg("zed")
	}

	kilo := func(h *Home) string { return h.or("KILO_CONFIG_DIR", h.xdg("kilo")) }
	gemini := func(h *Home) string { return filepath.Join(h.or("GEMINI_CLI_HOME", h.Dir), ".gemini") }

	return []*Agent{
		{
			ID:     "claude-code",
			Name:   "Claude Code",
			cli:    "claude",
			format: jsonAt(shapePlain, mcpServers),
			file: func(h *Home) string {
				return filepath.Join(h.or("CLAUDE_CONFIG_DIR", h.Dir), ".claude.json")
			},
			found:  only(claude),
			skills: under(claude, "skills"),
		},
		{
			ID: "claude-desktop", Name: "Claude Desktop", format: jsonAt(shapePlain, mcpServers),
			file: claudeDesktopFile, found: claudeDesktopFolders,
			Then: "Quit Claude Desktop completely and open it again.",
		},
		{
			ID: "codex", Name: "Codex", format: format{
				lang: langTOML, shape: shapePlain, at: []string{mcpServersKey},
			},
			file: under(codex, "config.toml"), found: only(codex),
		},
		{
			ID: "cursor", Name: "Cursor", format: jsonAt(shapeTyped, mcpServers),
			file: fixed(".cursor", "mcp.json"), found: only(fixed(".cursor")),
		},
		{
			ID:     "vscode",
			Name:   "VS Code",
			format: jsonAt(shapeCopilot, mcpServers),
			file:   under(copilot, "mcp-config.json"),
			shared: true,
			found:  only(func(h *Home) string { return h.config("Code") }),
			Then:   "VS Code shares this file with GitHub Copilot CLI and asks once whether to trust it.",
		},
		{
			ID: "copilot", Name: "GitHub Copilot CLI", format: jsonAt(shapeCopilot, mcpServers),
			file: under(copilot, "mcp-config.json"), found: only(copilot),
		},
		plainAgent("gemini", "Gemini CLI", gemini, "settings.json"),
		plainAgent("windsurf", "Windsurf", fixed(".codeium", "windsurf"), "mcp_config.json"),
		{
			ID: "zed", Name: "Zed", format: jsonAt(shapePlain, "context_servers"),
			file: under(zed, "settings.json"), found: only(zed),
		},
		{
			ID: "opencode", Name: "opencode", format: jsonAt(shapeLocal, "mcp"),
			file: opencodeFile, also: opencodeFiles, nested: []string{serveArg, "servers"},
			found: only(opencodeFolder, func(h *Home) string { return h.xdg("opencode") }),
		},
		{
			ID: "kilo", Name: "Kilo Code", format: jsonAt(shapeLocal, "mcp"),
			file: under(kilo, "kilo.jsonc"), found: only(kilo),
		},
		{
			ID: "cline", Name: "Cline", format: jsonAt(shapePlain, mcpServers),
			file: func(h *Home) string {
				return h.or("CLINE_MCP_SETTINGS_PATH",
					filepath.Join(cline(h), "data", "settings", "cline_mcp_settings.json"))
			},
			found: only(cline), skills: under(cline, "skills"),
		},
		plainAgent("roo", "Roo Code", roo, "settings", "mcp_settings.json"),
		{
			ID:     "kiro",
			Name:   "Kiro",
			format: jsonAt(shapePlain, mcpServers),
			file: under(
				kiro,
				"settings",
				"mcp.json",
			),
			found:  only(kiro),
			skills: under(kiro, "skills"),
		},
		{
			ID: "devin", Name: "Devin", format: jsonAt(shapePlain, mcpServers),
			file: under(devin, "mcp_config.json"), found: only(devin, fixed(".devin")),
		},
		plainAgent("junie", "Junie", fixed(".junie"), "mcp", "mcp.json"),
		plainAgent("qoder", "Qoder CLI", either("QODER_CONFIG_DIR", ".qoder"), "settings.json"),
		{
			ID: "amp", Name: "Amp", format: jsonAt(shapePlain, "amp.mcpServers"),
			file: fixed(".config", "amp", "settings.json"), found: only(fixed(".config", "amp")),
		},
		plainAgent("warp", "Warp", fixed(".warp"), ".mcp.json"),
		{
			ID: "factory", Name: "Factory Droid", format: jsonAt(shapeTyped, mcpServers),
			file: fixed(".factory", "mcp.json"), found: only(fixed(".factory")),
		},
		plainAgent("tabnine", "Tabnine CLI", fixed(".tabnine", "agent"), "settings.json"),
		plainAgent("tabnine-ide", "Tabnine in the editor", fixed(".tabnine"), "mcp_servers.json"),
		{
			ID: "firebender", Name: "Firebender", format: jsonAt(shapeTyped, mcpServers),
			file: fixed(".firebender", "firebender.json"), found: only(fixed(".firebender")),
		},
		plainAgent("pi", "pi", either("PI_CODING_AGENT_DIR", ".pi", "agent"), "mcp.json"),
		{
			ID: "goose", Name: "Goose", format: format{
				lang: langYAML, shape: shapeGoose, at: []string{"extensions"},
			},
			file: under(gooseFolder, "config.yaml"), found: only(gooseFolder),
		},
		{
			ID: "continue", Name: "Continue", format: format{
				lang: langYAML, shape: shapeContinue, at: []string{mcpServers}, list: true,
			},
			file:     under(either("CONTINUE_GLOBAL_DIR", ".continue"), "config.yaml"),
			found:    only(either("CONTINUE_GLOBAL_DIR", ".continue")),
			editOnly: true,
		},
		{
			ID: "hermes", Name: "Hermes Agent", format: format{
				lang: langYAML, shape: shapePlain, at: []string{mcpServersKey},
			},
			file: under(hermesFolder, "config.yaml"), found: only(hermesFolder),
		},
		{
			ID: "vibe", Name: "Mistral Vibe", format: format{
				lang: langTOML, shape: shapeTransport, at: []string{mcpServersKey}, list: true,
			},
			file:  under(either("VIBE_HOME", ".vibe"), "config.toml"),
			found: only(either("VIBE_HOME", ".vibe")),
		},
		{
			ID: "zeroclaw", Name: "ZeroClaw", format: format{
				lang: langTOML, shape: shapeNamed, at: []string{"mcp", "servers"}, list: true,
			},
			file:  under(either("ZEROCLAW_CONFIG_DIR", ".zeroclaw"), "config.toml"),
			found: only(either("ZEROCLAW_CONFIG_DIR", ".zeroclaw")),
			Then:  "An agent uses it once one of its mcp_bundles names rtly.",
		},
		{
			ID: "openclaw", Name: "OpenClaw", format: jsonAt(shapePlain, "mcp", "servers"),
			file: func(h *Home) string {
				return h.or("OPENCLAW_CONFIG_PATH", h.in(".openclaw", "openclaw.json"))
			},
			found: only(fixed(".openclaw")),
		},
		{
			ID: "nanobot", Name: "nanobot", format: jsonAt(shapePlain, "tools", mcpServers),
			file: fixed(".nanobot", "config.json"), found: only(fixed(".nanobot")),
		},
		plainAgent("deepcode", "Deep Code", fixed(".deepcode"), "settings.json"),
		plainAgent("lm-studio", "LM Studio", fixed(".lmstudio"), "mcp.json"),
		plainAgent("amazon-q", "Amazon Q Developer", fixed(".aws", "amazonq"), "mcp.json"),
	}
}

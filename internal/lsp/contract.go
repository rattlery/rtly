// Package lsp serves editors over the Language Server Protocol.
package lsp

// ServerCommand is the rtly command an editor starts, over stdio.
const ServerCommand = "lsp"

// An editor's language client registers these ids itself, so its own commands need other ones.
const (
	CommandSearch          = "rattlery.server.search"
	CommandSearchContracts = "rattlery.server.searchContracts"
	CommandAdd             = "rattlery.server.add"
	CommandRemove          = "rattlery.server.remove"
	CommandUpdate          = "rattlery.server.update"
	CommandAudit           = "rattlery.server.audit"
	CommandFetch           = "rattlery.server.fetch"
	CommandVerify          = "rattlery.server.verify"
)

const (
	SettingsSection = "rattlery"
	LanguageRattle  = "rattle"
	LanguageAntt    = "antt"
	RattleExtension = ".rt"
	DiagnosticName  = "rtly"
)

// Settings is sent as initializationOptions, and under SettingsSection
// in workspace/didChangeConfiguration.
type Settings struct {
	Offline *bool `json:"offline,omitempty"`
	// Trusted says that the user trusts the open folders, so their rtly.toml may name a host. It
	// is read from initializationOptions only, and absent means not trusted.
	Trusted *bool `json:"trusted,omitempty"`
	// Language is "auto", "on" or "off", and absent means auto.
	Language string `json:"language,omitempty"`
	// Others names the other active extensions that serve Rattle or AnTT.
	Others      []string       `json:"others,omitempty"`
	Check       *CheckSettings `json:"check,omitempty"`
	Hints       *bool          `json:"hints,omitempty"`
	Lint        *bool          `json:"lint,omitempty"`
	Prereleases *bool          `json:"prereleases,omitempty"`
	// Path is the rtly the editor starts.
	Path string `json:"path,omitempty"`
}

// CheckSettings says when and how sources are checked.
type CheckSettings struct {
	// On is "save", "demand" or "off".
	On        string   `json:"on,omitempty"`
	Arguments []string `json:"arguments,omitempty"`
	// Timeout is in seconds.
	Timeout int `json:"timeout,omitempty"`
	Threads int `json:"threads,omitempty"`
}

// CommandArgs is the only argument of a command. Folder is the file URI of the project folder
// or of a file in it, and every command takes it. The result is the object "rtly <command> --json"
// prints, which holds "error" with "code", "message" and "exit" when the command failed.
type CommandArgs struct {
	Folder string `json:"folder"`
	// search and searchContracts.
	Query string `json:"query,omitempty"`
	// add, remove and update, where no package means all.
	Packages []string `json:"packages,omitempty"`
	// search and searchContracts.
	Limit int `json:"limit,omitempty"`
	// add.
	Dev    bool `json:"dev,omitempty"`
	DryRun bool `json:"dryRun,omitempty"`
	// update.
	Latest bool `json:"latest,omitempty"`
}

package editorsetup

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
)

const (
	windows = "windows"
	darwin  = "darwin"
)

// places are the folders that editors keep their settings in.
type places struct {
	on            *Machine
	config, local string
}

type editor struct {
	parts func(places) []part
	// without names what the editor lacks on its own, so that the setting does nothing.
	name, needs, without string
}

func editors() []editor {
	return []editor{
		{nvimParts, "nvim", "Neovim 0.11 or later.", ""},
		{vimParts, "vim", "", "the vim-lsp plugin"},
		{helixParts, "helix", "", ""},
		{emacsParts, "emacs", "Then run M-x eglot in a Rattle file.", ""},
		{sublimeParts, "sublime", "", "the LSP package"},
		{zedParts, "zed", "", "a Rattle extension for Zed, which does not exist yet"},
		{kateParts, "kate", "Turn on the LSP Client plugin.", ""},
		{kakouneParts, "kakoune", "", "kakoune-lsp"},
	}
}

func (m *Machine) places() places {
	return places{
		on:     m,
		config: cmp.Or(m.Getenv("XDG_CONFIG_HOME"), filepath.Join(m.Dir, ".config")),
		local:  cmp.Or(m.Getenv("LOCALAPPDATA"), filepath.Join(m.Dir, "AppData", "Local")),
	}
}

func nvimParts(where places) []part {
	config := where.config
	if where.on.GOOS == windows && where.on.Getenv("XDG_CONFIG_HOME") == "" {
		config = where.local
	}

	return []part{own(filepath.Join(config, "nvim", "plugin", "rattlery.lua"), nvim)}
}

func vimParts(where places) []part {
	dir := ".vim"
	if where.on.GOOS == windows {
		dir = "vimfiles"
	}

	return []part{own(filepath.Join(where.on.Dir, dir, "plugin", "rattlery.vim"), vim)}
}

func helixParts(where places) []part {
	config := where.config
	if where.on.GOOS == windows {
		config = where.on.Config
	}

	return []part{{
		path: filepath.Join(config, "helix", "languages.toml"),
		text: helix, keys: nil, mode: appendedTOML,
	}}
}

func emacsParts(where places) []part {
	return []part{{path: where.emacsInit(), text: emacs, keys: nil, mode: appended}}
}

func kakouneParts(where places) []part {
	path := filepath.Join(where.config, "kak", "kakrc")

	return []part{{path: path, text: kakoune, keys: nil, mode: appended}}
}

func zedParts(where places) []part {
	path := filepath.Join(where.config, "zed", "settings.json")
	if where.on.GOOS == windows {
		path = filepath.Join(where.on.Config, "Zed", "settings.json")
	}

	return []part{{path: path, text: zed, keys: []string{"lsp", "rattlery"}, mode: merged}}
}

func sublimeParts(where places) []part {
	config, name := where.config, "sublime-text"
	if where.on.GOOS == windows || where.on.GOOS == darwin {
		config, name = where.on.Config, "Sublime Text"
	}

	user := filepath.Join(config, name, "Packages", "User")

	return []part{
		{
			path: filepath.Join(user, "LSP.sublime-settings"), text: sublime,
			keys: []string{"clients", "rtly"}, mode: merged,
		},
		own(filepath.Join(user, "Rattle.sublime-syntax"), sublimeSyntax),
	}
}

func kateParts(where places) []part {
	config := where.config
	data := cmp.Or(where.on.Getenv("XDG_DATA_HOME"), filepath.Join(where.on.Dir, ".local", "share"))

	switch where.on.GOOS {
	case windows:
		config, data = where.local, where.local
	case darwin:
		config, data = where.on.Config, where.on.Config
	default:
	}

	return []part{
		{
			path: filepath.Join(config, "kate", "lspclient", "settings.json"), text: kate,
			keys: []string{"servers", "rattle"}, mode: merged,
		},
		own(filepath.Join(data, "org.kde.syntax-highlighting", "syntax", "rattle.xml"), kateSyntax),
	}
}

func own(path, text string) part {
	return part{path: path, text: text, keys: nil, mode: ownFile}
}

// emacsInit is the init file that Emacs would read.
func (where places) emacsInit() string {
	machine := where.on

	home := machine.Getenv("HOME")
	if home == "" {
		home = machine.Dir
		if machine.GOOS == windows {
			home = machine.Config
		}
	}

	usual := filepath.Join(home, ".emacs.d", "init.el")
	all := []string{
		filepath.Join(home, ".emacs"), filepath.Join(home, ".emacs.el"), usual,
		filepath.Join(where.config, "emacs", "init.el"),
	}

	found := slices.IndexFunc(all, func(name string) bool {
		_, err := os.Stat(name)

		return err == nil
	})
	if found < 0 {
		return usual
	}

	return all[found]
}

const nvim = `vim.filetype.add({ extension = { rt = "rattle", antt = "antt" } })
vim.lsp.config("rtly", {
  cmd = { "rtly", "lsp" },
  filetypes = { "rattle", "antt" },
  root_markers = { "rtly.toml", "rattlery.json", "antt-project.json", "MODULE.bazel" },
})
vim.lsp.enable("rtly")
`

const vim = `autocmd BufRead,BufNewFile *.rt set filetype=rattle
autocmd BufRead,BufNewFile *.antt set filetype=antt
autocmd User lsp_setup call lsp#register_server({
      \ 'name': 'rtly',
      \ 'cmd': {info -> ['rtly', 'lsp']},
      \ 'allowlist': ['rattle', 'antt'],
      \ })
`

const helix = `# >>> rtly >>>
[language-server.rtly]
command = "rtly"
args = ["lsp"]

[[language]]
name = "rattle"
scope = "source.rattle"
file-types = ["rt", "antt"]
roots = ["rtly.toml", "rattlery.json", "antt-project.json", "MODULE.bazel"]
comment-token = "//"
language-servers = ["rtly"]
# <<< rtly <<<
`

const emacs = `;; >>> rtly >>>
(define-derived-mode rattle-mode prog-mode "Rattle")
(add-to-list 'auto-mode-alist '("\\.\\(rt\\|antt\\)\\'" . rattle-mode))
(with-eval-after-load 'eglot
  (add-to-list 'eglot-server-programs '(rattle-mode "rtly" "lsp")))
;; <<< rtly <<<
`

const kakoune = `# >>> rtly >>>
hook global BufCreate .*[.](rt|antt) %{ set-option buffer filetype rattle }
hook global BufSetOption filetype=rattle %{
    set-option buffer lsp_servers %{
        [rtly]
        command = "rtly"
        args = ["lsp"]
        root_globs = ["rtly.toml", "rattlery.json", "antt-project.json", "MODULE.bazel"]
    }
}
# <<< rtly <<<
`

const zed = `{
  "lsp": {
    "rattlery": { "binary": { "path": "rtly", "arguments": ["lsp"] } }
  }
}
`

const sublime = `{
  "clients": {
    "rtly": { "enabled": true, "command": ["rtly", "lsp"], "selector": "source.rattle" }
  }
}
`

const sublimeSyntax = `%YAML 1.2
---
name: Rattle
file_extensions: [rt, antt]
scope: source.rattle
contexts:
  main:
    - match: //.*
      scope: comment.line.rattle
`

const kate = `{
  "servers": {
    "rattle": {
      "command": ["rtly", "lsp"],
      "highlightingModeRegex": "^Rattle$",
      "rootIndicationFileNames": ["rtly.toml", "rattlery.json", "antt-project.json", "MODULE.bazel"]
    }
  }
}
`

const kateSyntax = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE language>
<language name="Rattle" section="Sources" extensions="*.rt;*.antt" version="1" kateversion="5.0">
  <highlighting>
    <contexts>
      <context name="Normal" attribute="Normal" lineEndContext="#stay"/>
    </contexts>
    <itemDatas>
      <itemData name="Normal" defStyleNum="dsNormal"/>
    </itemDatas>
  </highlighting>
  <general>
    <comments>
      <comment name="singleLine" start="//"/>
    </comments>
  </general>
</language>
`

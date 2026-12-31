package editorsetup_test

import (
	"encoding/json"
	"encoding/xml"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/rattlery/rtly/internal/editorsetup"
	"go.yaml.in/yaml/v4"
)

// Every written file is read by a parser of its format.
func TestWrittenFilesParse(t *testing.T) {
	t.Parallel()

	for _, name := range editorsetup.Names() {
		for _, one := range apply(t, name, machine(t)) {
			var (
				got any
				err error
			)

			switch filepath.Ext(one.Path) {
			case ".json", ".sublime-settings":
				err = json.Unmarshal(one.Data, &got)
			case ".toml":
				err = toml.Unmarshal(one.Data, &got)
			case ".sublime-syntax":
				// Sublime asks for the 1.2 line, which this parser refuses.
				body, found := strings.CutPrefix(string(one.Data), "%YAML 1.2\n")
				if !found {
					t.Error(one.Path, "has no YAML 1.2 line")
				}

				err = yaml.Unmarshal([]byte(body), &got)
			case ".xml":
				err = xml.Unmarshal(one.Data, new(struct{}))
			default:
				// Lua, Vimscript, Elisp and kakrc have no parser here. Their editors read them below.
			}

			if err != nil {
				t.Error(name, one.Path, err)
			}
		}
	}
}

// editorRuns loads the written file in the editor itself, headless, and writes to the file in
// RESULT what the editor made of it.
func editorRuns(t *testing.T, program, written, script string, args ...string) string {
	t.Helper()

	path, err := exec.LookPath(program)
	if err != nil {
		t.Skip(program + " is not on this machine")
	}

	dir := t.TempDir()
	result := filepath.ToSlash(filepath.Join(dir, "result"))
	run := filepath.Join(dir, "run")
	script = strings.NewReplacer("WRITTEN", filepath.ToSlash(written), "RESULT", result).
		Replace(script)
	script = strings.ReplaceAll(script, "DIR", filepath.ToSlash(dir))

	err = os.WriteFile(run, []byte(script), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	//nolint:gosec // an editor of this machine on files of the test
	out, err := exec.CommandContext(t.Context(), path, append(args, filepath.ToSlash(run))...).
		CombinedOutput()

	got, readErr := os.ReadFile(result) //nolint:gosec // a file of the test
	if readErr != nil {
		t.Fatal(err, readErr, string(out))
	}

	return strings.Join(strings.Fields(string(got)), " ")
}

func TestVimReadsItsSetup(t *testing.T) {
	t.Parallel()

	written := apply(t, "vim", machine(t))[0]

	// This holds on a machine with no Vim: a continuation line starts with one backslash.
	if strings.Contains(string(written.Data), `\\`) {
		t.Error("a line continuation is doubled")
	}

	got := editorRuns(t, "vim", written.Path, `call mkdir('DIR/autoload', 'p')
call writefile(['function! lsp#register_server(info)',
      \ 'let g:got = a:info.name . ": " . join(a:info.cmd({}))',
      \ 'endfunction'], 'DIR/autoload/lsp.vim')
let &runtimepath = 'DIR,' . &runtimepath
let g:got = 'not registered'
try
  source WRITTEN
  doautocmd User lsp_setup
  edit some.rt
  let g:got .= ' ' . &filetype
catch
  let g:got = v:exception
endtry
call writefile([g:got], 'RESULT')
qa!
`, "-es", "-N", "-u", "NONE", "-i", "NONE", "-S")
	if got != "rtly: rtly lsp rattle" {
		t.Error(got)
	}
}

func TestNeovimReadsItsSetup(t *testing.T) {
	t.Parallel()

	written := apply(t, "nvim", machine(t))[0]

	got := editorRuns(t, "nvim", written.Path, `local ok, err = pcall(dofile, "WRITTEN")
local got = ok and table.concat(vim.lsp.config.rtly.cmd, " ") or err
vim.fn.writefile({ got }, "RESULT")
`, "--headless", "-u", "NONE", "-i", "NONE", "-l")
	if got != "rtly lsp" {
		t.Error(got)
	}
}

func TestEmacsReadsItsSetup(t *testing.T) {
	t.Parallel()

	written := apply(t, "emacs", machine(t))[0]

	got := editorRuns(t, "emacs", written.Path, `(require 'eglot)
(load "WRITTEN")
(with-temp-file "RESULT"
  (insert (format "%s %s"
                  (cdr (assq 'rattle-mode eglot-server-programs))
                  (assoc-default "some.rt" auto-mode-alist 'string-match))))
`, "--batch", "-Q", "-l")
	if got != "(rtly lsp) rattle-mode" {
		t.Error(got)
	}
}

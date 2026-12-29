package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/rattlery/rtly/internal/say"
)

const (
	editorExtension = "rattlery.rattlery"
	editorFile      = ".vscode/extensions.json"
	editorAdvice    = "{\n  \"recommendations\": [\"" + editorExtension + "\"]\n}\n"
)

func recommendEditor(deps env, dir string) {
	path := filepath.Join(dir, filepath.FromSlash(editorFile))

	_, err := os.Lstat(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return
	}

	err = writeNew(path, editorAdvice)
	if err != nil {
		warn(deps, []string{err.Error()})

		return
	}

	say.Printf(deps.stdout, "Wrote %s, so VS Code offers the Rattlery extension\n", editorFile)
}

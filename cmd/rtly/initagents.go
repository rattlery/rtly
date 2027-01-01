package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
)

const (
	flagAgents = "--agents"
	agentsHint = "For coding agents: rtly init --agents writes an AGENTS.md with these commands."
	codeLine   = "Code is in src/lib.rt, proofs in proofs/Lib.antt"
)

func initAgents(deps env, args []string) error {
	rest := slices.DeleteFunc(
		slices.Clone(args),
		func(arg string) bool { return arg == flagAgents },
	)

	flag := slices.IndexFunc(rest, func(arg string) bool { return strings.HasPrefix(arg, "-") })
	if flag >= 0 {
		return usageError(flagAgents + " takes only a folder, not " + rest[flag] + ". " + initUsage)
	}

	if len(rest) > 1 {
		return usageError(initUsage)
	}

	dir := "."
	if len(rest) == 1 {
		dir = rest[0]
	}

	err := needFolder(dir)
	if err != nil {
		return err
	}

	text, err := agentsFor(dir)
	if err != nil {
		return err
	}

	path := filepath.Join(dir, agentsFile)
	deps.put("file", path)

	//nolint:gosec // the project folder
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, newFilePerm)
	if errors.Is(err, fs.ErrExist) {
		say.Printf(
			deps.stdout,
			"%s is there already, so nothing changed. Paste what you need from this:\n\n%s",
			path,
			text,
		)

		return nil
	}

	if err != nil {
		return refuse(err.Error())
	}

	_, err = file.WriteString(text)

	err = errors.Join(err, file.Close())
	if err != nil {
		return refuse(err.Error())
	}

	deps.put("written", true)
	say.Printf(deps.stdout, "Wrote %s\n", path)

	return nil
}

func agentsFor(dir string) (string, error) {
	full, err := filepath.Abs(dir)
	if err != nil {
		return "", fetch.Fail(fetch.ErrRefused, err.Error()) //nolint:wrapcheck // worded here
	}

	name, template := filepath.Base(full), newAppAgents

	var manifest struct {
		Name string `json:"name"`
	}

	//nolint:gosec // the project folder
	data, err := os.ReadFile(filepath.Join(dir, pack.ManifestFile))
	if err == nil && json.Unmarshal(data, &manifest) == nil && manifest.Name != "" {
		name, template = oneLine(manifest.Name), newAgents
	}

	text := strings.Replace(template, "%s", name, 1)

	for _, source := range []string{srcLib, srcMain} {
		_, err = os.Stat(filepath.Join(dir, filepath.FromSlash(source)))
		if err == nil {
			if source == srcMain && template == newAppAgents {
				text = strings.Replace(newProgramAgents, "%s", name, 1)
			}

			return strings.Replace(text, srcLib, source, 1), nil
		}
	}

	text = strings.Replace(text, codeLine+", and rattlery.json", "rattlery.json", 1)

	return strings.Replace(text, codeLine+". ", "", 1), nil
}

func hintAgents(deps env, dir string) {
	_, err := os.Lstat(filepath.Join(dir, agentsFile))
	if errors.Is(err, fs.ErrNotExist) {
		say.Printf(deps.stdout, "%s\n", agentsHint)
	}
}

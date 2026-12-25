package assistants

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/swap"
)

// The permissions of a config that rtly creates: these files often hold tokens.
const (
	configPerm fs.FileMode = 0o600
	folderPerm fs.FileMode = 0o700
)

// Action says what happened to the config of one agent, or would in a dry run.
type Action string

// The actions.
const (
	Added   Action = "added"
	Updated Action = "updated"
	Removed Action = "removed"
	// Already is an add that had nothing to do, Absent a removal that had nothing to do.
	Already Action = "already"
	Absent  Action = "absent"
	// Kept is an entry named rtly that starts something else.
	Kept   Action = "kept"
	Failed Action = "failed"
)

// Change is the result for one agent. Paths lists what was written or deleted.
type Change struct {
	Err     error
	Action  Action
	Snippet string
	// Other is what a kept entry starts.
	Other string
	Paths []string
}

type entryState int

const (
	stateNone entryState = iota
	stateSet
	// stateStale starts an rtly that is gone.
	stateStale
	stateOther
)

func (a Agent) read(h Home) ([]byte, error) {
	data, err := swap.Read(a.file(h))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, wrap("read it", err)
	}

	return data, nil
}

func (a Agent) state(h Home) (entryState, string, []byte, error) {
	text, err := a.read(h)
	if err != nil {
		return stateNone, "", nil, err
	}

	plain, err := swap.Text(text)
	if err != nil {
		return stateNone, "", nil, err //nolint:wrapcheck // already worded
	}

	doc, err := decode(a.format.lang, plain)
	if err != nil {
		return stateNone, "", nil, err
	}

	entry, held, err := a.format.server(doc)
	if err != nil || !held {
		return stateNone, "", text, err
	}

	program, args := launched(entry)
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(program)), ".exe")

	if program != h.Program && name != serverName || len(args) != 1 || args[0] != serveArg {
		return stateOther, program, text, nil
	}

	_, err = os.Stat(program)
	if filepath.IsAbs(program) && errors.Is(err, fs.ErrNotExist) {
		return stateStale, program, text, nil
	}

	return stateSet, program, text, nil
}

// SetUp reports whether the agent starts rtly mcp and has the skill.
func (a Agent) SetUp(h Home) bool {
	state, _, _, err := a.state(h)

	return err == nil && state == stateSet && len(a.staleSkills(h)) == 0
}

// Registered reports whether the agent has an entry that starts rtly mcp.
func (a Agent) Registered(h Home) bool {
	state, _, _, err := a.state(h)

	return err == nil && (state == stateSet || state == stateStale)
}

var (
	errNotFound = errors.New("it was not found on this machine, so no folder was made for it")
	errChanged  = errors.New("it changed while rtly was editing it, so run the command again")
)

// Add registers rtly mcp with the agent and writes the skill.
func (a Agent) Add(ctx context.Context, h Home, dry bool) Change {
	if !a.Found(h) {
		return a.failed(h, errNotFound)
	}

	state, held, text, err := a.state(h)
	if err != nil {
		return a.failed(h, err)
	}

	out := Change{Action: Already, Paths: nil, Snippet: "", Other: "", Err: nil}

	switch state {
	case stateOther:
		return a.kept(h, held)
	case stateNone:
		out.Action, err = Added, a.write(ctx, h, text, changeAdd, dry)
	case stateStale:
		out.Action, err = Updated, a.write(ctx, h, text, changeRepoint, dry)
	case stateSet:
	}

	if err != nil {
		return a.failed(h, err)
	}

	if out.Action != Already {
		out.Paths = append(out.Paths, a.file(h))
	}

	written, err := writeSkills(a.staleSkills(h), dry)
	if err != nil {
		return a.failed(h, err)
	}

	if len(written) > 0 && out.Action == Already {
		out.Action = Updated
	}

	out.Paths = append(out.Paths, written...)

	return out
}

// Remove takes the entry and the agent's own copy of the skill out again.
// The shared skill goes once no agent starts rtly.
func (a Agent) Remove(ctx context.Context, h Home, dry bool, gone []string) Change {
	state, held, text, err := a.state(h)
	if err != nil {
		return a.failed(h, err)
	}

	out := Change{Action: Absent, Paths: nil, Snippet: "", Other: "", Err: nil}

	switch state {
	case stateOther:
		return a.kept(h, held)
	case stateSet, stateStale:
		err = a.write(ctx, h, text, changeRemove, dry)
		if err != nil {
			return a.failed(h, err)
		}

		out.Action, out.Paths = Removed, []string{a.file(h)}
	case stateNone:
	}

	var folders []string
	if a.skills != nil {
		folders = append(folders, filepath.Join(a.skills(h), serverName))
	}

	stillUsed := slices.ContainsFunc(Agents(), func(other Agent) bool {
		leaving := dry && slices.Contains(gone, other.ID)

		return !leaving && other.Registered(h)
	})
	if !stillUsed {
		folders = append(folders, sharedSkill(h))
	}

	deleted, err := removeSkills(folders, dry)
	if err != nil {
		return a.failed(h, err)
	}

	if len(deleted) > 0 {
		out.Action = Removed
		out.Paths = append(out.Paths, deleted...)
	}

	return out
}

func (a Agent) kept(h Home, other string) Change {
	return Change{Action: Kept, Paths: []string{a.file(h)}, Snippet: "", Other: other, Err: nil}
}

func (a Agent) failed(h Home, err error) Change {
	return Change{
		Action:  Failed,
		Paths:   []string{a.file(h)},
		Snippet: a.format.snippet(h.Program),
		Other:   "",
		Err:     err,
	}
}

func (a Agent) write(ctx context.Context, h Home, text []byte, what change, dry bool) error {
	// The agent's command cannot repoint, and removing then adding would drop the entry's other fields.
	if a.cli != "" && what != changeRepoint {
		return a.runCLI(ctx, h, what, dry)
	}

	next, err := a.format.rewrite(text, what, h.Program)
	if err != nil || dry {
		return err
	}

	path := a.file(h)

	err = os.MkdirAll(filepath.Dir(path), folderPerm)
	if err != nil {
		return wrap("make its folder", err)
	}

	now, err := a.read(h)
	if err != nil {
		return err
	}

	if !bytes.Equal(now, text) {
		return errChanged
	}

	return swap.File(path, next, configPerm) //nolint:wrapcheck // already worded
}

// typed is a command line to paste into a shell.
func typed(args []string) string {
	words := slices.Clone(args)
	for i, word := range words {
		if strings.Contains(word, " ") {
			words[i] = `"` + word + `"`
		}
	}

	return strings.Join(words, " ")
}

func (a Agent) runCLI(ctx context.Context, h Home, what change, dry bool) error {
	add := []string{"mcp", "add", "--scope", "user", serverName, "--", h.Program, serveArg}
	remove := []string{"mcp", "remove", "--scope", "user", serverName}

	program, err := h.LookPath(a.cli)
	if err != nil {
		by := add
		if what == changeRemove {
			by = remove
		}

		return wrap(
			"the "+a.cli+" command is not on PATH, so run: "+a.cli+" "+typed(by),
			err,
		)
	}

	if dry {
		return nil
	}

	if what == changeRemove {
		_, err = h.Run(ctx, program, remove...)
		if err != nil {
			return wrap(a.cli+" mcp remove failed", err)
		}
	}

	if what == changeAdd {
		_, err = h.Run(ctx, program, add...)
		if err != nil {
			return wrap(a.cli+" mcp add failed", err)
		}
	}

	state, _, _, err := a.state(h)
	if err == nil && (state == stateSet) == (what == changeRemove) {
		err = errors.New("its config file does not show the change")
	}

	return err
}

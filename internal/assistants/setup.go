package assistants

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
	Err error
	// SkillErr is a failure of the skill alone, beside what Action says of the config.
	SkillErr error
	Action   Action
	Snippet  string
	// Other says what a kept entry is, and Name what the entry of a failed change is called.
	Other, Name string
	Paths       []string
	// Left are skill files rtly did not write and so did not delete.
	Left []string
}

type entryState int

const (
	stateNone entryState = iota
	stateSet
	// stateStale starts an rtly that is gone.
	stateStale
	stateOther
)

func (a *Agent) read(h *Home) ([]byte, error) {
	data, err := swap.Read(a.file(h))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, wrap("read it", err)
	}

	return data, nil
}

func (a *Agent) doc(h *Home) ([]byte, map[string]any, error) {
	text, err := a.read(h)
	if err != nil {
		return nil, nil, err
	}

	plain, err := swap.Text(text)
	if err != nil {
		return nil, nil, err //nolint:wrapcheck // already worded
	}

	doc, err := decode(a.format.lang, plain)

	return text, doc, err
}

//nolint:revive // the four are read together
func (a *Agent) state(
	h *Home,
) (entryState, string, []byte, error) {
	text, doc, err := a.doc(h)
	if err != nil {
		return stateNone, "", nil, err
	}

	entry, held, err := a.format.server(doc)
	if err != nil || !held {
		return stateNone, "", text, err
	}

	if !h.starts(entry) {
		return stateOther, describe(entry), text, nil
	}

	program, _ := launched(entry)

	_, err = os.Stat(program)
	if filepath.IsAbs(program) && errors.Is(err, fs.ErrNotExist) {
		return stateStale, program, text, nil
	}

	return stateSet, program, text, nil
}

// describe says what an entry of someone else starts or connects to.
func describe(entry map[string]any) string {
	if program, args := launched(entry); program != "" {
		words := append(make([]string, 0, len(args)+1), program)
		for _, arg := range args {
			words = append(words, fmt.Sprint(arg))
		}

		return "it starts " + typed(words)
	}

	for _, key := range []string{"url", "serverUrl", "httpUrl", "uri"} {
		if address, ok := entry[key].(string); ok && address != "" {
			return "it connects to " + address
		}
	}

	return "it names no command and no address"
}

// SetUp reports whether the agent starts rtly mcp and has the skill.
func (a *Agent) SetUp(h *Home) bool {
	state, _, _, err := a.holding(h).state(h)

	return err == nil && state == stateSet && len(a.staleSkills(h)) == 0
}

// Registered reports whether the agent has an entry that starts rtly mcp.
func (a *Agent) Registered(h *Home) bool {
	state, _, _, err := a.holding(h).state(h)

	return err == nil && (state == stateSet || state == stateStale)
}

var (
	errNoConfig = errors.New(
		"the file does not exist, and one made by rtly would hide your other settings")
	errNotFound = errors.New("it was not found on this machine, so no folder was made for it")
	errChanged  = errors.New("it changed while rtly was editing it, so run the command again")
	errNotShown = errors.New("its config file does not show the change")
)

// Unreadable is the config of the agent that cannot be read, and why.
func (a *Agent) Unreadable(h *Home) (string, error) {
	for _, one := range a.places(h) {
		_, err := one.names(h)
		if err != nil {
			return one.file(h), err
		}
	}

	return "", nil
}

// Add registers rtly mcp with the agent and writes the skill.
//
//nolint:cyclop // one case per branch, read in one place
func (a *Agent) Add(
	ctx context.Context,
	h *Home,
	dry bool,
) Change {
	if !a.Found(h) {
		return a.failed(h, errNotFound)
	}

	one := a.holding(h)

	state, held, text, err := one.state(h)
	if err != nil {
		return one.failed(h, err)
	}

	out := Change{
		Action: Already, Paths: nil, Snippet: "", Other: "", Name: "", Left: nil,
		Err: nil, SkillErr: nil,
	}

	switch state {
	case stateOther:
		return one.kept(h, held)
	case stateNone:
		_, missing := os.Stat(one.file(h))
		if one.editOnly && errors.Is(missing, fs.ErrNotExist) {
			return one.failed(h, errNoConfig)
		}

		out.Action, err = Added, one.write(ctx, h, text, changeAdd, dry)
	case stateStale:
		out.Action, err = Updated, one.write(ctx, h, text, changeRepoint, dry)
	case stateSet:
	default:
	}

	if err != nil {
		return one.failed(h, err)
	}

	if out.Action != Already {
		out.Paths = append(out.Paths, one.file(h))
	}

	written, err := writeSkills(a.staleSkills(h), dry)
	if len(written) > 0 && out.Action == Already {
		out.Action = Updated
	}

	out.Paths = append(out.Paths, written...)
	out.SkillErr = err

	return out
}

// Remove takes the entry and the agent's own copy of the skill out again.
// The shared skill goes once no agent starts rtly.
//
//nolint:cyclop // one case per branch, read in one place
func (a *Agent) Remove(
	ctx context.Context,
	h *Home,
	dry bool,
	gone []string,
) Change {
	out := Change{
		Action: Absent, Paths: nil, Snippet: "", Other: "", Name: "", Left: nil,
		Err: nil, SkillErr: nil,
	}

	var other *Change

	for _, one := range a.held(h) {
		state, held, text, err := one.state(h)
		if err != nil {
			return one.failed(h, err)
		}

		switch state {
		case stateOther:
			kept := one.kept(h, held)
			other = &kept
		case stateSet, stateStale:
			err = one.write(ctx, h, text, changeRemove, dry)
			if err != nil {
				return one.failed(h, err)
			}

			out.Action = Removed
			if !slices.Contains(out.Paths, one.file(h)) {
				out.Paths = append(out.Paths, one.file(h))
			}
		case stateNone:
		default:
		}
	}

	if other != nil && out.Action == Absent {
		return *other
	}

	deleted, left, err := removeSkills(a.leavingSkills(h, dry, gone), dry)
	if len(deleted) > 0 {
		out.Action = Removed
		out.Paths = append(out.Paths, deleted...)
	}

	out.Left, out.SkillErr = left, err

	return out
}

// leavingSkills are the skill folders that nothing uses once this agent is removed.
func (a *Agent) leavingSkills(h *Home, dry bool, gone []string) []string {
	shared := sharedSkill(h)
	stillUsed := slices.ContainsFunc(Agents(), func(other *Agent) bool {
		leaving := dry && slices.Contains(gone, other.ID)

		return !leaving && other.Registered(h)
	})

	var folders []string

	if a.skills != nil {
		own := filepath.Join(a.skills(h), serverName)
		// A link may make the folder of the agent the shared one.
		if !stillUsed || !sameFolder(own, shared) {
			folders = append(folders, own)
		}
	}

	if !stillUsed {
		folders = append(folders, shared)
	}

	return folders
}

func sameFolder(one, other string) bool {
	first, firstErr := os.Stat(one)
	second, secondErr := os.Stat(other)

	return firstErr == nil && secondErr == nil && os.SameFile(first, second)
}

func (a *Agent) kept(h *Home, other string) Change {
	return Change{
		Action: Kept, Paths: []string{a.file(h)}, Snippet: "", Other: other, Name: "", Left: nil,
		Err: nil, SkillErr: nil,
	}
}

func (a *Agent) failed(h *Home, err error) Change {
	return Change{
		Action:   Failed,
		Paths:    []string{a.file(h)},
		Snippet:  a.format.snippet(h.Program),
		Name:     a.format.key(),
		Other:    "",
		Left:     nil,
		Err:      err,
		SkillErr: nil,
	}
}

//nolint:revive // dry is the --dry-run flag
func (a *Agent) write(
	ctx context.Context,
	h *Home,
	text []byte,
	what change,
	dry bool,
) error {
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

//nolint:revive // dry is the --dry-run flag
func (a *Agent) runCLI(
	ctx context.Context,
	h *Home,
	what change,
	dry bool,
) error {
	add := []string{serveArg, "add", "--scope", "user", serverName, "--", h.Program, serveArg}
	remove := []string{"mcp", "remove", "--scope", "user", a.format.key()}

	program, err := h.LookPath(a.cli)
	if err != nil {
		return wrap("the "+a.cli+" command is not on PATH, "+
			"so open a shell where it works and run this again", err)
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
		err = errNotShown
	}

	return err
}

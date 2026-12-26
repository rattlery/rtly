package assistants

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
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

func (a *Agent) read(home *Home) ([]byte, error) {
	data, err := swap.Read(a.file(home))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	if err != nil {
		return nil, wrap("read it", err)
	}

	return data, nil
}

//nolint:gocritic // named results are refused by nonamedreturns
func (a *Agent) doc(home *Home) ([]byte, map[string]any, error) {
	text, err := a.read(home)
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

//nolint:revive,gocritic // the four are read together, named results are refused by nonamedreturns
func (a *Agent) state(
	home *Home,
) (entryState, string, []byte, error) {
	text, doc, err := a.doc(home)
	if err != nil {
		return stateNone, "", nil, err
	}

	entry, held, err := a.format.server(doc)
	if err != nil || !held {
		return stateNone, "", text, err
	}

	if !home.starts(entry) {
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
	// Arguments, query and user info can hold tokens, so only the program or the host is named.
	if program, _ := launched(entry); program != "" {
		if !filepath.IsAbs(program) || strings.Contains(program, "=") {
			program, _, _ = strings.Cut(program, " ")
		}

		return "it starts " + filepath.Base(program)
	}

	for _, key := range []string{"url", "serverUrl", "httpUrl", "uri"} {
		if address, ok := entry[key].(string); ok && address != "" {
			parsed, err := url.Parse(address)
			if err != nil || parsed.Host == "" {
				return "it connects to an address"
			}

			return "it connects to " + parsed.Host
		}
	}

	return "it names no command and no address"
}

// SetUp reports whether the agent starts rtly mcp and has the skill.
func (a *Agent) SetUp(home *Home) bool {
	state, _, _, err := a.holding(home).state(home)

	return err == nil && state == stateSet && len(a.staleSkills(home)) == 0
}

// Registered reports whether the agent has an entry that starts rtly mcp.
func (a *Agent) Registered(home *Home) bool {
	state, _, _, err := a.holding(home).state(home)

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
func (a *Agent) Unreadable(home *Home) (string, error) {
	for _, one := range a.places(home) {
		_, err := one.names(home)
		if err != nil {
			return one.file(home), err
		}
	}

	return "", nil
}

// Add registers rtly mcp with the agent and writes the skill.
//
//nolint:cyclop // one case per branch, read in one place
func (a *Agent) Add(
	ctx context.Context,
	home *Home,
	dry bool,
) Change {
	if !a.Found(home) {
		return a.failed(home, errNotFound)
	}

	one := a.holding(home)

	state, held, text, err := one.state(home)
	if err != nil {
		return one.failed(home, err)
	}

	out := Change{
		Action: Already, Paths: nil, Snippet: "", Other: "", Name: "", Left: nil,
		Err: nil, SkillErr: nil,
	}

	//nolint:exhaustive // the other states need nothing
	switch state {
	case stateOther:
		return one.kept(home, held)
	case stateNone:
		_, missing := os.Stat(one.file(home))
		if one.editOnly && errors.Is(missing, fs.ErrNotExist) {
			return one.failed(home, errNoConfig)
		}

		out.Action, err = Added, one.write(ctx, home, text, changeAdd, dry)
	case stateStale:
		out.Action, err = Updated, one.write(ctx, home, text, changeRepoint, dry)
	default:
	}

	if err != nil {
		return one.failed(home, err)
	}

	if out.Action != Already {
		out.Paths = append(out.Paths, one.file(home))
	}

	written, err := writeSkills(a.staleSkills(home), dry)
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
	home *Home,
	dry bool,
	gone []string,
) Change {
	out := Change{
		Action: Absent, Paths: nil, Snippet: "", Other: "", Name: "", Left: nil,
		Err: nil, SkillErr: nil,
	}

	var other *Change

	for _, one := range a.held(home) {
		state, held, text, err := one.state(home)
		if err != nil {
			return one.failedAfter(home, err, out.Paths)
		}

		//nolint:exhaustive // the other states need nothing
		switch state {
		case stateOther:
			kept := one.kept(home, held)
			other = &kept
		case stateSet, stateStale:
			copied, err := one.keepCopy(home, text, dry)
			if err != nil {
				return one.failedAfter(home, err, out.Paths)
			}

			if copied != "" {
				out.Paths = append(out.Paths, copied)
			}

			err = one.write(ctx, home, text, changeRemove, dry)
			if err != nil {
				return one.failedAfter(home, err, out.Paths)
			}

			one.dropMadeFile(home)

			out.Action = Removed
			if !slices.Contains(out.Paths, one.file(home)) {
				out.Paths = append(out.Paths, one.file(home))
			}
		default:
		}
	}

	if other != nil && out.Action == Absent {
		return *other
	}

	deleted, left, err := removeSkills(a.leavingSkills(home, dry, gone), dry)
	if len(deleted) > 0 {
		out.Action = Removed
		out.Paths = append(out.Paths, deleted...)
	}

	out.Left, out.SkillErr = left, err

	return out
}

// dropMadeFile deletes the file that VS Code and Copilot CLI share, and its folder, when nothing
// is in either but what an add by rtly writes and a remove leaves.
func (a *Agent) dropMadeFile(home *Home) {
	if a.format.shape != shapeCopilot || copilotRan(home, a.file(home)) {
		return
	}

	added, err := a.format.rewrite(nil, changeAdd, home.Program)
	if err != nil {
		return
	}

	left, err := a.format.rewrite(added, changeRemove, home.Program)

	now, readErr := a.read(home)
	if err != nil || readErr != nil || !bytes.Equal(now, left) {
		return
	}

	_ = os.Remove(a.file(home))               //nolint:errcheck // an empty file does no harm
	_ = os.Remove(filepath.Dir(a.file(home))) //nolint:errcheck // it stays when it is not empty
}

// leavingSkills are the skill folders that nothing uses once this agent is removed.
func (a *Agent) leavingSkills(home *Home, dry bool, gone []string) []string {
	shared := sharedSkill(home)
	stillUsed := slices.ContainsFunc(Agents(), func(other *Agent) bool {
		leaving := dry && slices.Contains(gone, other.ID)

		// A config that cannot be read may still name rtly.
		_, unread := other.Unreadable(home)

		return !leaving && (other.Registered(home) || unread != nil)
	})

	var folders []string

	if a.skills != nil {
		own := filepath.Join(a.skills(home), serverName)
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

func (a *Agent) kept(home *Home, other string) Change {
	return Change{
		Action: Kept, Paths: []string{a.file(home)}, Snippet: "", Other: other, Name: "", Left: nil,
		Err: nil, SkillErr: nil,
	}
}

func (a *Agent) failed(home *Home, err error) Change {
	return Change{
		Action:   Failed,
		Paths:    []string{a.file(home)},
		Snippet:  a.format.snippet(home.Program),
		Name:     a.format.key(),
		Other:    "",
		Left:     nil,
		Err:      err,
		SkillErr: nil,
	}
}

func (a *Agent) failedAfter(home *Home, err error, changed []string) Change {
	out := a.failed(home, err)
	out.Paths = append(out.Paths, changed...)

	return out
}

//nolint:revive // dry is the --dry-run flag
func (a *Agent) write(
	ctx context.Context,
	home *Home,
	text []byte,
	what change,
	dry bool,
) error {
	// The agent's command cannot repoint, and removing then adding would drop the entry's other fields.
	if a.cli != "" && what != changeRepoint {
		return a.runCLI(ctx, home, what, dry)
	}

	next, err := a.format.rewrite(text, what, home.Program)
	if err != nil || dry {
		return err
	}

	path := a.file(home)

	err = os.MkdirAll(filepath.Dir(path), folderPerm)
	if err != nil {
		return wrap("make its folder", err)
	}

	now, err := a.read(home)
	if err != nil {
		return err
	}

	if !bytes.Equal(now, text) {
		return errChanged
	}

	return swap.File(path, next, configPerm) //nolint:wrapcheck // already worded
}

// keepCopy saves the config before an entry that the user named goes, with whatever they added to it.
//
//nolint:revive // dry is the --dry-run flag
func (a *Agent) keepCopy(home *Home, text []byte, dry bool) (string, error) {
	if dry || a.format.key() == serverName {
		return "", nil
	}

	name, err := backUp(a.file(home), text[:0:0], configPerm)
	if err != nil {
		return "", wrap("keep a copy of it", err)
	}

	return name, nil
}

//nolint:revive // dry is the --dry-run flag
func (a *Agent) runCLI(
	ctx context.Context,
	home *Home,
	what change,
	dry bool,
) error {
	add := []string{serveArg, "add", "--scope", "user", serverName, "--", home.Program, serveArg}
	remove := []string{"mcp", "remove", "--scope", "user", a.format.key()}

	program, err := home.LookPath(a.cli)
	if err != nil {
		//nolint:err113 // the message is the whole of it
		return fmt.Errorf("the %s command is not on PATH, "+
			"so open a shell where it works and run this again", a.cli)
	}

	if dry {
		return nil
	}

	if what == changeRemove {
		_, err = home.Run(ctx, program, remove...)
		if err != nil {
			return wrap(a.cli+" mcp remove failed", err)
		}
	}

	if what == changeAdd {
		_, err = home.Run(ctx, program, add...)
		if err != nil {
			return wrap(a.cli+" mcp add failed", err)
		}
	}

	state, _, _, err := a.state(home)
	if err == nil && (state == stateSet) == (what == changeRemove) {
		err = errNotShown
	}

	return err
}

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/assistants"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
	"github.com/rattlery/rtly/internal/winstall"
)

const flagAll = "--all"

type removal struct {
	program, home, cache, bazel, config string
	managed                             string
	agents                              []string
	all                                 bool
}

func planRemoval(program string) (removal, error) {
	var plan removal

	home, err := toolchain.DefaultRoot()
	if err != nil {
		return plan, err //nolint:wrapcheck // worded by toolchain
	}

	plan.program, plan.home = program, home

	plan.cache = rtlyFolder(os.UserCacheDir())
	plan.config = rtlyFolder(os.UserConfigDir())

	// Bazel writes under the account's ~/.cache, which XDG_CACHE_HOME and macOS do not move.
	if dir := bazel.CacheDir(); plan.cache == "" ||
		!strings.HasPrefix(dir, plan.cache+string(filepath.Separator)) {
		plan.bazel = dir
	}

	if strings.Contains(filepath.ToSlash(program), "/Cellar/") {
		plan.managed = "brew uninstall rtly"
	}

	if strings.HasPrefix(filepath.ToSlash(program), "/nix/store/") {
		plan.managed = "nix profile remove rtly"
	}

	return plan, nil
}

func rtlyFolder(base string, err error) string {
	if err != nil {
		return ""
	}

	return filepath.Join(base, "rtly")
}

func exists(path string) bool {
	_, err := os.Lstat(path)

	return err == nil
}

func (p *removal) targets() []string {
	out := []string{}
	if p.managed == "" {
		out = append(out, p.program)
	}

	got := toolchain.Split(p.home)
	out = append(append(out, got.Versions...), got.Work...)

	for _, name := range []string{"workspaces", ".rtly"} {
		out = append(out, filepath.Join(p.home, name))
	}

	out = append(out, p.cache, p.bazel)
	if p.all {
		out = append(out, p.config)
	}

	return slices.DeleteFunc(out, func(path string) bool { return path == "" || !exists(path) })
}

// selfRemove removes rtly on Linux and macOS, where no installer keeps a list of what it put.
func selfRemove(ctx context.Context, deps env, program string, args []string) error {
	yes, all := false, false

	for _, arg := range args {
		switch arg {
		case flagYes:
			yes = true
		case flagAll:
			all = true
		default:
			return usageError("Usage: rtly self uninstall [--yes] [--all]")
		}
	}

	plan, err := planRemoval(program)
	if err != nil {
		return err
	}

	plan.all = all
	plan.agents = agentsToClear(plan.managed)

	plan.sayRemoves(deps)

	if !yes && !agreed(deps) {
		say.Printf(
			deps.stdout,
			"Nothing was removed. To remove without the question: rtly self uninstall --yes\n",
		)

		return nil
	}

	return plan.run(ctx, deps)
}

func (p *removal) sayRemoves(deps env) {
	say.Printf(deps.stdout, "This removes:\n")

	for _, path := range p.targets() {
		say.Printf(deps.stdout, "  %s\n", path)
	}

	if len(p.agents) > 0 {
		say.Printf(
			deps.stdout,
			"  the rtly server and skill in: %s\n",
			strings.Join(p.agents, ", "),
		)
	}

	if p.all {
		say.Printf(deps.stdout, "It signs this device out. The config folder holds your keys.\n")
	}
}

// windowsUninstall takes the flags the other platforms have. Nothing here asks.
func windowsUninstall(ctx context.Context, deps env, args []string, remove func() error) error {
	other := func(arg string) bool { return arg != flagYes && arg != flagAll }
	if slices.ContainsFunc(args, other) {
		return usageError("Usage: rtly self uninstall [--yes] [--all]")
	}

	removed := remove()
	if errors.Is(removed, winstall.ErrNotOurs) {
		return removed
	}

	failed := errors.Join(removed, clearAgents(ctx, deps, agentsToClear("")))

	if slices.Contains(args, flagAll) {
		signOut(ctx, deps)

		config := rtlyFolder(os.UserConfigDir())

		err := os.RemoveAll(config)
		if err == nil {
			say.Printf(deps.stdout, "With --all, signed this device out and removed %s\n", config)
		} else {
			failed = errors.Join(failed,
				fmt.Errorf("remove %s: %w. Delete it yourself", config, err))
		}
	}

	return notAllRemoved(failed)
}

func notAllRemoved(failed error) error {
	if failed == nil {
		return nil
	}

	return refuse("not everything was removed:\n" + failed.Error())
}

func agreed(deps env) bool {
	say.Printf(deps.stdout, "Remove them? [y/N] ")

	answer, err := bufio.NewReader(deps.stdin).ReadString('\n')
	if err != nil && answer == "" {
		return false
	}

	return strings.EqualFold(strings.TrimSpace(answer), "y")
}

func (p *removal) run(ctx context.Context, deps env) error {
	programs := installedPrograms()

	if p.all {
		signOut(ctx, deps)
	}

	var failed []error

	err := clearAgents(ctx, deps, p.agents)
	if err != nil {
		failed = append(failed, err)
	}

	for _, tool := range []string{rattleName, anttTool} {
		if toolchain.Ours(p.home, tool) {
			failed = append(failed, os.Remove(filepath.Join(p.home, "bin", tool)))
		}
	}

	for _, path := range p.targets() {
		gone := os.RemoveAll(path)
		if gone != nil {
			failed = append(failed, fmt.Errorf("remove %s: %w. Delete it yourself", path, gone))

			continue
		}

		say.Printf(deps.stdout, "Removed %s\n", path)
	}

	// Only an empty folder goes: whatever is left in them is the user's.
	_ = os.Remove(filepath.Join(p.home, "bin"))        //nolint:errcheck // see above
	_ = os.Remove(filepath.Join(p.home, "toolchains")) //nolint:errcheck // see above
	_ = os.Remove(p.home)                              //nolint:errcheck // see above

	p.sayLeft(deps, programs)

	return notAllRemoved(errors.Join(failed...))
}

func (p *removal) sayLeft(deps env, programs []string) {
	left := []string{}
	if p.managed != "" {
		left = append(left, p.program+" (remove it with: "+p.managed+")")
	}

	if p.config != "" && exists(p.config) {
		left = append(left, p.config+" (settings and keys)")
	}

	if others := toolchain.Split(p.home).Others; len(others) > 0 {
		left = append(left, strings.Join(others, ", ")+" (not installed by rtly)")
	}

	if exists(p.home) {
		left = append(left, p.home+" (files rtly did not put there)")
	}

	if archives := fetch.DefaultCacheDir(); os.Getenv(fetch.CacheEnv) != "" && exists(archives) {
		left = append(left, archives+" (the cache RTLY_CACHE names: rtly cache clean empties it)")
	}

	for _, program := range programs {
		left = append(left, program+" (installed with rtly install)")
	}

	left = append(
		left,
		"each project's .rtly folder, and any PATH line you added to your shell profile",
	)

	if _, signedIn := keep.Default(deps.client.Base).Load(); signedIn {
		left = append(
			left,
			"your sign-in (rtly self uninstall --all, or rtly logout first, removes it)",
		)
	}

	say.Printf(deps.stdout, "Left:\n  %s\n", strings.Join(left, "\n  "))
}

func signOut(ctx context.Context, deps env) {
	err := logoutCmd(ctx, deps, nil)
	if err == nil {
		return
	}

	deps.errlog.Printf("Warning: the hub could not revoke this login: %v.", err)

	err = keep.Default(deps.client.Base).Delete()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		deps.errlog.Printf("Warning: %v.", err)
	}
}

func installedPrograms() []string {
	state, err := loadInstalls()
	if err != nil {
		return nil
	}

	var out []string

	for _, name := range slices.Sorted(maps.Keys(state)) {
		for _, program := range state[name].Programs {
			out = append(out, program.Path)
		}
	}

	return out
}

// agentsToClear are the agents that start rtly, none when a package manager keeps the program.
func agentsToClear(managed string) []string {
	home, err := thisHome()
	if err != nil || managed != "" {
		return nil
	}

	var out []string

	for _, agent := range assistants.Agents() {
		if agent.Registered(&home) {
			out = append(out, agent.ID)
		}
	}

	return out
}

func clearAgents(ctx context.Context, deps env, agents []string) error {
	if len(agents) == 0 {
		return nil
	}

	return mcpCmd(ctx, deps, append([]string{cmdRemove}, agents...))
}

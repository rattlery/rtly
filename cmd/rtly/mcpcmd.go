package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/assistants"
	"github.com/rattlery/rtly/internal/say"
)

const (
	keyAgents   = "agents"
	statusFound = "not_set_up"
	statusSetUp = "set_up"
	// mcpArgs is more than install, the flags and every agent by name.
	mcpArgs = 64
	keyFile = "file"
)

var (
	// thisHome and mayPrompt are replaced by tests, which must never touch the real home.
	thisHome  = assistants.ThisUser //nolint:gochecknoglobals // replaced by tests
	mayPrompt = canAsk              //nolint:gochecknoglobals // replaced by tests
	errAgents = errors.New("not every agent could be changed")
)

type setup struct {
	home         assistants.Home
	named, chose []*assistants.Agent
	remove       bool
	all, dry     bool
}

func mcpCmd(ctx context.Context, deps env, args []string) error {
	job, err := parseSetup(args)
	if err != nil {
		return err
	}

	job.home, err = thisHome()
	if err != nil {
		return err
	}

	switch {
	case len(job.named) > 0:
		job.chose = job.named
	case job.all || job.dry:
		job.chose = foundAgents(&job.home)
	case mayPrompt(deps) && len(foundAgents(&job.home)) > 0:
		job.chose = job.ask(deps)
		if len(job.chose) == 0 {
			say.Printf(deps.stdout, "Nothing changed.\n")

			return nil
		}
	default:
		job.list(deps)

		return nil
	}

	return job.apply(ctx, deps)
}

//nolint:cyclop // one case per branch, read in one place
func parseSetup(
	args []string,
) (setup, error) {
	var job setup

	if args[0] != wordInstall && args[0] != cmdRemove {
		msg := "rtly mcp takes install or remove, or nothing to serve"
		if near := closest(args[0], []string{wordInstall, cmdRemove}); len(near) > 0 {
			msg += ". Did you mean " + near[0] + "?"
		}

		return job, usageError(msg)
	}

	job.remove = args[0] == cmdRemove
	known := assistants.Agents()
	ids := make([]string, 0, len(known))

	for _, agent := range known {
		ids = append(ids, agent.ID)
	}

	for _, arg := range args[1:] {
		index := slices.Index(ids, arg)

		switch {
		case arg == flagAll:
			job.all = true
		case arg == flagDryRun:
			job.dry = true
		case index >= 0:
			job.named = append(job.named, known[index])
		default:
			return job, usageError(unknownAgent(arg, ids))
		}
	}

	if job.all && len(job.named) > 0 {
		return job, usageError("give agent names or --all, not both")
	}

	return job, nil
}

func unknownAgent(arg string, ids []string) string {
	near := slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
		return !strings.HasPrefix(id, arg+"-")
	})
	if len(near) == 0 {
		near = closest(arg, append(slices.Clone(ids), flagAll, flagDryRun))
		near = near[:min(len(near), 1)]
	}

	if len(near) == 0 || len(arg) <= maxDistance {
		return "unknown agent or flag " + arg + ": the agents are " + strings.Join(ids, ", ")
	}

	return "unknown agent or flag " + arg + ", did you mean " + strings.Join(near, " or ") +
		"? rtly help mcp lists the agents"
}

func foundAgents(home *assistants.Home) []*assistants.Agent {
	return slices.DeleteFunc(assistants.Agents(), func(agent *assistants.Agent) bool {
		return !agent.Found(home)
	})
}

func (s *setup) ask(deps env) []*assistants.Agent {
	var chosen []*assistants.Agent

	answers := bufio.NewReader(deps.stdin)

	for _, agent := range foundAgents(&s.home) {
		question := "Set up rtly in " + agent.Name + "?"

		if s.remove {
			path, err := agent.Unreadable(&s.home)
			if err != nil {
				say.Printf(
					deps.stdout,
					"%s: skipped, %s cannot be read: %v\n",
					agent.Name,
					path,
					err,
				)

				continue
			}

			if !agent.Registered(&s.home) {
				continue
			}

			question = "Remove rtly from " + agent.Name + "?"
		} else if agent.SetUp(&s.home) {
			say.Printf(deps.stdout, "%s: already set up\n", agent.Name)

			continue
		}

		say.Printf(deps.stdout, "%s [y/N] ", question)

		answer, err := answers.ReadString('\n')
		if word := strings.ToLower(strings.TrimSpace(answer)); word == "y" || word == wordYes {
			chosen = append(chosen, agent)
		}

		if err != nil {
			break
		}
	}

	return chosen
}

// list says what is on this machine and changes nothing.
func (s *setup) list(deps env) {
	found := foundAgents(&s.home)
	if len(found) == 0 {
		s.noAgents(deps)

		return
	}

	for _, agent := range found {
		status, words := statusFound, "not set up"
		if agent.SetUp(&s.home) {
			status, words = statusSetUp, "set up"
		}

		say.Printf(deps.stdout, "%s (%s): %s\n", agent.Name, agent.ID, words)
		deps.add(keyAgents, map[string]any{
			"id": agent.ID, keyName: agent.Name, "status": status, keyFile: agent.File(&s.home),
		})
	}

	word := wordInstall
	if s.remove {
		word = cmdRemove
	}

	say.Printf(deps.stdout, "Nothing changed. Run rtly mcp %s --all, or name the agents.\n", word)
}

func (s *setup) noAgents(deps env) {
	deps.put(keyAgents, []any{})

	if s.remove {
		say.Printf(deps.stdout, "No AI coding agent found, so there is nothing to remove.\n")

		return
	}

	say.Printf(
		deps.stdout,
		"No AI coding agent found. Any MCP client can run this stdio server: %s mcp\n",
		s.home.Program,
	)
}

func (s *setup) apply(ctx context.Context, deps env) error {
	if len(s.chose) == 0 {
		s.noAgents(deps)

		return nil
	}

	gone := make([]string, 0, len(s.chose))
	for _, agent := range s.chose {
		gone = append(gone, agent.ID)
	}

	failed := 0

	deps.put(keyAgents, []any{})

	for _, agent := range s.chose {
		var done assistants.Change
		if s.remove {
			done = agent.Remove(ctx, &s.home, s.dry, gone)
		} else {
			done = agent.Add(ctx, &s.home, s.dry)
		}

		if done.Action == assistants.Failed || done.SkillErr != nil {
			failed++
		}

		s.report(deps, agent, &done)
	}

	if failed > 0 {
		return fmt.Errorf("%w: %d of %d", errAgents, failed, len(s.chose))
	}

	return nil
}

//nolint:cyclop,funlen // one case per branch, read in one place, one case per result
func (s *setup) report(
	deps env,
	agent *assistants.Agent,
	done *assistants.Change,
) {
	config := agent.File(&s.home)
	if done.Action == assistants.Failed || done.Action == assistants.Kept {
		config = done.Paths[0]
	}

	row := map[string]any{
		"id":     agent.ID,
		keyName:  agent.Name,
		"status": string(done.Action),
		"file":   config,
		"paths":  append([]string{}, done.Paths...),
	}
	if s.dry {
		row["dry_run"] = true
	}

	words := map[assistants.Action]string{
		assistants.Added: "added", assistants.Updated: "updated", assistants.Removed: "removed",
		assistants.Already: "already set up", assistants.Absent: "nothing to remove",
	}
	if s.dry {
		words[assistants.Added], words[assistants.Updated] = "would add", "would update"
		words[assistants.Removed] = "would remove"
	}

	switch done.Action {
	case assistants.Failed:
		row[keyError] = done.Err.Error()
		say.Printf(deps.stdout, "%s: not changed, %s: %v\n", agent.Name, config, done.Err)

		if len(done.Paths) > 1 {
			say.Printf(deps.stdout, "  already changed: %s\n", strings.Join(done.Paths[1:], ", "))
		}

		if s.remove {
			say.Printf(deps.stdout, "To remove it by hand, delete the server named %s in %s\n",
				done.Name, config)
		} else {
			row["snippet"] = done.Snippet
			say.Printf(
				deps.stdout,
				"To add it by hand, put this into %s:\n%s\n",
				config,
				done.Snippet,
			)
		}
	case assistants.Kept:
		row["starts"] = done.Other
		say.Printf(deps.stdout,
			"%s: left alone, the server named rtly in %s is not rtly's own entry: %s\n",
			agent.Name, config, done.Other)
	case assistants.Added,
		assistants.Updated,
		assistants.Removed,
		assistants.Already,
		assistants.Absent:
		where := ""
		if len(done.Paths) > 0 {
			where = " (" + strings.Join(done.Paths, ", ") + ")"
		}

		say.Printf(deps.stdout, "%s: %s%s\n", agent.Name, words[done.Action], where)

		if done.Action == assistants.Added && agent.Then != "" && !s.dry {
			row["then"] = agent.Then
			say.Printf(deps.stdout, "  %s\n", agent.Then)
		}
	default:
	}

	s.reportSkill(deps, done, row)
	deps.add(keyAgents, row)
}

func (s *setup) reportSkill(deps env, done *assistants.Change, row map[string]any) {
	for _, path := range done.Left {
		say.Printf(deps.stdout, "  left %s, it is not the file rtly wrote\n", path)
	}

	if len(done.Left) > 0 {
		row["left"] = done.Left
	}

	if done.SkillErr != nil {
		verb := "written"
		if s.remove {
			verb = "removed"
		}

		row["skill_error"] = done.SkillErr.Error()
		say.Printf(deps.stdout, "  the skill was not %s: %v\n", verb, done.SkillErr)
	}
}

// agentsWithout is the line of rtly doctor for agents that could use rtly and do not.
func agentsWithout() string {
	home, err := thisHome()
	if err != nil {
		return ""
	}

	var names []string

	for _, agent := range foundAgents(&home) {
		if !agent.Registered(&home) {
			names = append(names, agent.Name)
		}
	}

	if len(names) == 0 {
		return ""
	}

	return "INFO  AI agents without rtly: " + strings.Join(names, ", ") + " (rtly mcp install)\n"
}

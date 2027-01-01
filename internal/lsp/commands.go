package lsp

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/rattlery/rtly/internal/bazel"
)

const methodCommand = "workspace/executeCommand"

type commandParams struct {
	Command   string        `json:"command"`
	Arguments []CommandArgs `json:"arguments"`
}

// CommandRun is what rtly is run with for a command, and whether it changes the project.
type CommandRun struct {
	Line   []string
	Writes bool
}

func runs() map[string]func(*CommandArgs) CommandRun {
	return map[string]func(*CommandArgs) CommandRun{
		CommandSearch: func(args *CommandArgs) CommandRun { return searchRun(args) },
		CommandSearchContracts: func(args *CommandArgs) CommandRun {
			return searchRun(args, "--functions")
		},
		CommandAdd: addRun,
		CommandRemove: func(args *CommandArgs) CommandRun {
			return CommandRun{Line: append([]string{"remove"}, args.Packages...), Writes: true}
		},
		CommandUpdate: updateRun,
		CommandAudit:  reading("audit"),
		CommandFetch: func(*CommandArgs) CommandRun {
			return CommandRun{Line: []string{"fetch"}, Writes: true}
		},
		CommandVerify: reading("verify"),
	}
}

func reading(word string) func(*CommandArgs) CommandRun {
	return func(*CommandArgs) CommandRun { return CommandRun{Line: []string{word}, Writes: false} }
}

// The query goes after "--", so one that looks like a flag is searched for.
func searchRun(args *CommandArgs, flags ...string) CommandRun {
	line := append([]string{"search"}, flags...)
	if args.Limit > 0 {
		line = append(line, "--limit", strconv.Itoa(args.Limit))
	}

	line = append(line, "--", args.Query)

	return CommandRun{Line: line, Writes: false}
}

func addRun(args *CommandArgs) CommandRun {
	line := append([]string{"add"}, args.Packages...)
	if args.Dev {
		line = append(line, "--dev")
	}

	if args.DryRun {
		line = append(line, "--dry-run")
	}

	return CommandRun{Line: line, Writes: !args.DryRun}
}

func updateRun(args *CommandArgs) CommandRun {
	line := append([]string{"update"}, args.Packages...)
	if args.Latest {
		line = append(line, "--latest")
	}

	return CommandRun{Line: line, Writes: true}
}

// CommandLine is what rtly is run with for a command, and whether it changes the project.
func CommandLine(command string, args *CommandArgs) (CommandRun, error) {
	build, known := runs()[command]
	if !known {
		return refused("unknown command " + command)
	}

	flag := func(name string) bool { return strings.HasPrefix(name, "-") }
	if slices.ContainsFunc(args.Packages, flag) {
		return refused("a package cannot start with -")
	}

	return build(args), nil
}

func refused(message string) (CommandRun, error) {
	return CommandRun{Line: nil, Writes: false}, &Error{Code: codeInvalidParams, Message: message}
}

// Commands adds the commands of the contract to a server.
func Commands(server *Server) {
	server.Capabilities["executeCommandProvider"] = map[string]any{
		"commands": slices.Sorted(maps.Keys(runs())),
	}
	server.offer("workspaceFolders",
		map[string]any{"supported": true, "changeNotifications": true})
	server.Requests[methodCommand] = server.command
}

const oneArgument = "a command takes one object as its argument"

// asked is the command of a request, its one argument and the project folder it may run in.
func (s *Server) asked(raw json.RawMessage) (commandParams, string, error) {
	var params commandParams

	err := json.Unmarshal(raw, &params)
	if err != nil || len(params.Arguments) != 1 {
		return params, "", &Error{
			Code:    codeInvalidParams,
			Message: oneArgument,
		}
	}

	folder := params.Arguments[0].Folder

	dir, ok := s.ProjectDir(folder)
	if !ok {
		return params, "", &Error{Code: codeInvalidParams, Message: "folder is not a file URI"}
	}

	if !s.inWorkspace(folder) {
		return params, "", &Error{
			Code:    codeInvalidParams,
			Message: "nothing was run: the folder is outside the folders open in the editor",
		}
	}

	return params, dir, nil
}

func (s *Server) command(ctx context.Context, raw json.RawMessage) (any, error) {
	params, dir, err := s.asked(raw)
	if err != nil {
		return nil, err
	}

	args := &params.Arguments[0]

	run, err := CommandLine(params.Command, args)
	if err != nil {
		return nil, err
	}

	send := s.Child.Run
	if run.Writes {
		send = s.Child.Write
	}

	reply, err := send(ctx, dir, run.Line...)
	if err == nil && params.Command == CommandAdd && !args.Dev {
		reply = unbuildable(dir, reply)
	}

	return reply, err
}

const noBazel = "this folder has no MODULE.bazel to build the packages with. " +
	"To use them, add in your Bazel project, or start one with rtly new <name>."

// unbuildable warns, in a reply that did not fail, of a folder that cannot build what was added.
func unbuildable(dir string, reply json.RawMessage) json.RawMessage {
	if bazel.IsProject(dir) {
		return reply
	}

	var fields map[string]any

	err := json.Unmarshal(reply, &fields)
	if err != nil || fields == nil || fields["error"] != nil {
		return reply
	}

	list, ok := fields["warnings"].([]any)
	if !ok {
		list = nil
	}

	fields["warnings"] = append(list, noBazel)

	out, err := json.Marshal(fields)
	if err != nil {
		return reply
	}

	return out
}

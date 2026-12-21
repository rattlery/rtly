package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/say"
)

func shells() []string { return []string{"bash", "zsh", "fish", "powershell"} }

func commandNames() []string {
	var names []string

	for _, group := range helpGroups() {
		names = append(names, group.cmds...)
	}

	slices.Sort(names)

	return names
}

func completionCmd(_ context.Context, deps env, args []string) error {
	words := strings.Join(commandNames(), " ")

	var script string

	switch args[0] {
	case "bash":
		script = fmt.Sprintf("complete -W %q rtly\n", words)
	case "zsh":
		script = fmt.Sprintf("#compdef rtly\n_arguments '1:command:(%s)'\n", words)
	case "fish":
		script = fmt.Sprintf("complete -c rtly -n __fish_use_subcommand -f -a %q\n", words)
	case "powershell":
		script = fmt.Sprintf(
			"Register-ArgumentCompleter -Native -CommandName rtly -ScriptBlock {\n"+
				"  param($word)\n  '%s'.Split(' ') | Where-Object { $_ -like \"$word*\" }\n}\n",
			words,
		)
	default:
		return usageError("completion takes one of " + strings.Join(shells(), ", ") +
			". Usage: rtly completion <shell>")
	}

	say.Printf(deps.stdout, "%s", script)

	return nil
}

package main

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/say"
)

const cmdComplete = "__complete"

var flagWord = regexp.MustCompile(`--[a-zA-Z-]+`)

const bashScript = `_rtly() {
  local IFS=$'\n'
  COMPREPLY=($(rtly __complete "${COMP_WORDS[@]:1:COMP_CWORD}" 2>/dev/null))
}
complete -F _rtly rtly
`

const zshScript = `#compdef rtly
_rtly() {
  local -a items
  items=("${(@f)$(rtly __complete "${(@)words[2,CURRENT]}" 2>/dev/null)}")
  compadd -a items
}
if [ "$funcstack[1]" = "_rtly" ]; then _rtly "$@"; else compdef _rtly rtly; fi
`

const fishScript = `complete -c rtly -f -a \
  '(rtly __complete (commandline -opc)[2..-1] "$(commandline -ct)" 2>/dev/null)'
`

const powershellScript = `Register-ArgumentCompleter -Native -CommandName rtly -ScriptBlock {
  param($word, $ast)
  $words = @($ast.CommandElements | Select-Object -Skip 1 | ForEach-Object { $_.ToString() })
  # Windows PowerShell and PowerShell below 7.3 drop an empty argument to a program.
  if ($word -eq '') { $words += if ($PSVersionTable.PSVersion -lt '7.3') { '""' } else { '' } }
  rtly __complete @words 2>$null | ForEach-Object {
    [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)
  }
}
`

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
	scripts := map[string]string{
		"bash": bashScript, "zsh": zshScript, "fish": fishScript, "powershell": powershellScript,
	}

	script, ok := scripts[args[0]]
	if !ok {
		return usageError("completion takes one of " + strings.Join(shells(), ", ") +
			". Usage: rtly completion <shell>")
	}

	say.Printf(deps.stdout, "%s", script)

	return nil
}

func completeCmd(words []string) []string {
	if len(words) == 0 {
		return nil
	}

	cur, prior := words[len(words)-1], words[:len(words)-1]

	var cands []string

	if len(prior) == 0 {
		cands = commandNames()
	} else {
		cands = argWords(prior[0], prior[1:], cur)
	}

	cands = slices.DeleteFunc(cands, func(word string) bool {
		return !strings.HasPrefix(word, cur)
	})
	slices.Sort(cands)

	return slices.Compact(cands)
}

func argWords(name string, rest []string, cur string) []string {
	entry, known := docFor(name)
	if !known {
		return nil
	}

	if strings.HasPrefix(cur, "-") {
		return append(flagWord.FindAllString(entry.args, -1), "--help")
	}

	positional := len(slices.DeleteFunc(slices.Clone(rest), func(word string) bool {
		return strings.HasPrefix(word, "-")
	}))

	if slices.Contains(rest, flagClaims) || slices.Contains(rest, flagBazelrc) {
		return nil
	}

	words, listed := subWords()[name]
	if listed {
		return words
	}

	return packageWords(name, positional)
}

func packageWords(name string, positional int) []string {
	if name == cmdUninstall && positional == 0 {
		return programPackages()
	}

	if slices.Contains(
		[]string{
			cmdRemove, cmdUpdate, cmdWhy, cmdInfo, cmdDocs, cmdDiff, cmdOutdated, cmdAudit,
			cmdOverride,
		},
		name,
	) &&
		(positional == 0 || name == cmdRemove || name == cmdUpdate) {
		return installedNames()
	}

	return nil
}

const gitlabName = "gitlab"

func subWords() map[string][]string {
	return map[string][]string{
		cmdHelp:       slices.Concat(commandNames(), topicNames()),
		cmdCompletion: shells(),
		cmdBump:       {bumpPatch, bumpMinor, bumpMajor},
		cmdToolchain:  {wordInstall, wordStd, wordPin, cmdList, cmdRemove, wordCompare},
		cmdKey:        {"new", cmdAdd, "remove", subRequire, "off"},
		cmdLink:       {gitlabName},
		cmdUnlink:     {gitlabName},
		cmdSelf:       {cmdUpdate, cmdInstall, cmdUninstall},
		cmdCache:      {cacheDir, cacheInfo, cacheClean},
		cmdMCP:        {wordInstall, cmdRemove},
		cmdEditor:     {wordSetup, wordTrustFolder, wordUntrustFolder, wordTrustedFolders},
	}
}

func installedNames() []string {
	file, err := lock.Read(".")
	if err != nil {
		return nil
	}

	names := make([]string, 0, len(file.Packages))
	for _, pkg := range file.Packages {
		names = append(names, pkg.Name)
	}

	return names
}

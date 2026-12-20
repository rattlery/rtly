package main

import (
	"fmt"
	"io"
	"log"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/say"
)

const exitCodesText = `Exit codes:
  0  done
  1  refused, or the package or version does not exist
  2  bad usage
  3  verification failed
  4  the hub could not be reached, or it had a problem
  5  publishing is not possible on this system (x86-64 Linux only)`

const maxDistance = 2

type doc struct {
	name     string
	args     string
	summary  string
	need     string
	examples []string
}

const (
	cmdAdd     = "add"
	cmdFetch   = "fetch"
	cmdVerify  = "verify"
	cmdVersion = "version"
	cmdHelp    = "help"
)

func docs() []doc {
	return append(packageDocs(), toolDocs()...)
}

func packageDocs() []doc {
	return []doc{
		{
			name: cmdAdd, args: "<owner/name[@version]>", need: "a package, such as acme/widgets",
			summary:  "add a package to rtly.lock and install it",
			examples: []string{"rtly add acme/widgets", "rtly add acme/widgets@1.2.0"},
		},
		{
			name: cmdFetch, args: "", need: "",
			summary:  "install every package listed in rtly.lock",
			examples: []string{"rtly fetch"},
		},
		{
			name: cmdVerify, args: "", need: "",
			summary:  "check installed packages against rtly.lock and the hub",
			examples: []string{"rtly verify"},
		},
	}
}

func toolDocs() []doc {
	return []doc{
		{
			name: "publish", args: "[--yes] [dir]", need: "",
			summary:  "sign and publish the project in dir (default: here)",
			examples: []string{"rtly publish", "rtly publish --yes ./my-package"},
		},
		{
			name: "login", args: "", need: "",
			summary:  "check that your GitHub login works with the hub",
			examples: []string{"rtly login"},
		},
		{
			name:     "yank",
			args:     "<owner/name@version>",
			need:     "a package and version, such as acme/widgets@1.2.0",
			summary:  "mark a version as not installable by default",
			examples: []string{"rtly yank acme/widgets@1.2.0"},
		},
		{
			name:     "unyank",
			args:     "<owner/name@version>",
			need:     "a package and version, such as acme/widgets@1.2.0",
			summary:  "undo a yank",
			examples: []string{"rtly unyank acme/widgets@1.2.0"},
		},
		{
			name: "doctor", args: "", need: "",
			summary:  "check this machine and the hub",
			examples: []string{"rtly doctor"},
		},
		{
			name: "mcp", args: "", need: "",
			summary:  "serve rtly to an AI assistant over MCP (stdio)",
			examples: []string{"rtly mcp"},
		},
		{
			name: cmdVersion, args: "", need: "",
			summary:  "print the rtly version",
			examples: []string{"rtly version"},
		},
		{
			name: cmdHelp, args: "[command]", need: "",
			summary:  "print this help, or the help of one command",
			examples: []string{"rtly help add"},
		},
	}
}

func docFor(name string) (*doc, bool) {
	for _, entry := range docs() {
		if entry.name == name {
			return &entry, true
		}
	}

	return nil, false
}

func (entry *doc) usageLine() string {
	return strings.TrimSpace("rtly " + entry.name + " " + entry.args)
}

func printHelp(out io.Writer) {
	say.Printf(out, "rtly is the Rattlery client: fetch, verify and publish proved packages.\n\n")
	say.Printf(out, "Usage: rtly <command> [arguments]\n\nCommands:\n")

	for _, entry := range docs() {
		say.Printf(out, "  %-9s %s\n", entry.name, entry.summary)
	}

	say.Printf(out, "\nExamples:\n  rtly add acme/widgets\n  rtly verify\n  rtly publish\n")
	say.Printf(out, "\nRun rtly <command> --help for one command.\n")
	say.Printf(out, "The hub is https://api.rattlery.dev unless RTLY_HUB is set.\n\n")
	say.Printf(out, "%s\n", exitCodesText)
}

func printCommandHelp(out io.Writer, entry *doc) {
	say.Printf(out, "Usage: %s\n\n%s\n\nExamples:\n", entry.usageLine(), entry.summary)

	for _, example := range entry.examples {
		say.Printf(out, "  %s\n", example)
	}

	say.Printf(out, "\n%s\n", exitCodesText)
}

func isHelpFlag(arg string) bool { return arg == "-h" || arg == "--help" }

func hasHelpFlag(args []string) bool { return slices.ContainsFunc(args, isHelpFlag) }

func distance(left, right string) int {
	prev := make([]int, len(right)+1)
	for j := range prev {
		prev[j] = j
	}

	for row := 1; row <= len(left); row++ {
		cur := make([]int, len(right)+1)
		cur[0] = row

		for col := 1; col <= len(right); col++ {
			cost := 1
			if left[row-1] == right[col-1] {
				cost = 0
			}

			cur[col] = min(prev[col]+1, cur[col-1]+1, prev[col-1]+cost)
		}

		prev = cur
	}

	return prev[len(right)]
}

func unknownMessage(name string) string {
	best, bestDist := "", maxDistance+1

	for _, entry := range docs() {
		dist := distance(name, entry.name)
		if dist < bestDist {
			best, bestDist = entry.name, dist
		}
	}

	if best == "" {
		return fmt.Sprintf("unknown command %q. Run rtly --help.", name)
	}

	return fmt.Sprintf("unknown command %q. Did you mean %q? Run rtly --help.", name, best)
}

func missingMessage(entry *doc) string {
	return fmt.Sprintf("%s needs %s. Usage: %s", entry.name, entry.need, entry.usageLine())
}

func extraMessage(entry *doc) string {
	return fmt.Sprintf("too many arguments for %s. Usage: %s", entry.name, entry.usageLine())
}

func quickHelp(args []string, stdout io.Writer, errlog *log.Logger) (int, bool) {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "-V") {
		args = []string{cmdVersion}
	}

	if len(args) == 0 || isHelpFlag(args[0]) || args[0] == cmdHelp {
		return helpCmd(args, stdout, errlog), true
	}

	entry, known := docFor(args[0])
	if !known {
		errlog.Println("rtly:", unknownMessage(args[0]))

		return exitUsage, true
	}

	if hasHelpFlag(args[1:]) {
		printCommandHelp(stdout, entry)

		return exitOK, true
	}

	return 0, false
}

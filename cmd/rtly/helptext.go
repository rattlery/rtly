package main

import (
	"io"
	"log"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/rattlery/rtly/internal/say"
)

const (
	docsLink    = "https://rattlery.dev/commands"
	topicList   = "commands"
	topicNaming = "names"
	topicTrust  = "trust"
	topicJSON   = "json"
	flagColumn  = 30
	helpArgsMax = 2
)

func startGroups() []helpGroup {
	return []helpGroup{
		{"Find and add", []string{cmdSearch, cmdInfo, cmdDocs, cmdAdd, cmdRemove}},
		{"Look after a project", []string{cmdUpdate, cmdFetch, cmdTree, cmdVerify, cmdAudit}},
		{"Write your own", []string{cmdNew, cmdRun, cmdTest, cmdCheck, cmdLogin, cmdPublish}},
	}
}

func printGroups(out io.Writer, groups []helpGroup) {
	for _, group := range groups {
		say.Printf(out, "\n%s:\n", group.title)

		for _, name := range group.cmds {
			entry, _ := docFor(name)
			say.Printf(out, "  %-11s %s\n", entry.name, entry.summary)
		}
	}
}

func printHelp(out io.Writer) {
	say.Printf(
		out,
		"rtly is the Rattlery client: find, add, verify and publish packages.\n\n",
	)
	say.Printf(out, "Usage: rtly <command> [arguments]\n")
	printGroups(out, startGroups())
	say.Printf(out, "\nMore:\n"+
		"  rtly run, build, install, toolchain, doctor: programs and setup\n"+
		"  rtly help commands      every command, also init, lock, why, outdated, vendor\n"+
		"  rtly help <command>     its details and exit codes, --help its flags\n"+
		"  rtly help <topic>       names, trust, json, exit-codes or environment\n"+
		"  https://rattlery.dev/docs\n")
}

func topicNames() []string {
	return []string{topicList, topicNaming, topicTrust, topicJSON, "exit-codes", "environment"}
}

func printTopic(out io.Writer, topic string) bool {
	switch topic {
	case topicList:
		say.Printf(out, "Usage: rtly <command> [arguments]\n")
		printGroups(out, helpGroups())
	case topicNaming:
		say.Printf(out, "%s\n", namesNote)
	case topicTrust:
		say.Printf(out, "%s\n\n%s\n", wordsNote, tierNote)
	case topicJSON:
		say.Printf(out, "%s\n", jsonNote())
	case "exit-codes":
		say.Printf(out, "%s\n", exitCodesText())
	case "environment":
		say.Printf(out, "%s\n", environmentNote)
	default:
		return false
	}

	return true
}

const environmentNote = "--quiet (-q) keeps only warnings and errors. NO_COLOR turns colour off.\n" +
	"Once a day, on a terminal and outside CI, rtly says when something newer is out.\n" +
	"RTLY_NO_UPDATE_NOTIFIER=1 or notices = false in rtly/config.toml of your config folder turns it off.\n" +
	"The hub is https://api.rattlery.dev unless RTLY_HUB is set.\n" +
	"Each request tells it your rtly version, system, CI and command, and from an editor its name\n" +
	"and versions. RTLY_NO_STATS=1, DO_NOT_TRACK=1 or stats = false in rtly/config.toml: version only.\n\n" +
	"Also read:\n" +
	"  RTLY_FILES, RTLY_CACHE                  where archives come from, and the download cache\n" +
	"  RTLY_MIRROR                             the second host with the same files, empty for none\n" +
	"  RTLY_KEY                                your owner key file\n" +
	"  RTLY_OFFLINE                            1 asks nothing over the network, as --offline does\n" +
	"  RTLY_LOCAL_COMPILER                     1 uses only a compiler you built, as --local-compiler does,\n" +
	"                                          and so does local_compiler = true in rtly/config.toml\n" +
	"  RTLY_DOWNLOAD_COMPILER                  1 downloads our compiler unasked, as --download-compiler does,\n" +
	"                                          and so does download_compiler = true in rtly.toml\n" +
	"                                          or in rtly/config.toml\n" +
	"  RTLY_WITNESS_KEYS, RTLY_WITNESS_QUORUM  witnesses of the log, and how many must sign\n" +
	"                                          --witness-key <key>, on any command, adds one\n" +
	"  RTLY_INSTALL, RTLY_NO_MODIFY_PATH       where programs go, and leave PATH alone on Windows\n" +
	"  RTLY_RELEASES                           where self update looks\n" +
	"  RTLY_WAIT_FOR_LIMIT                     0 stops GitHub Actions waiting for the hourly limit\n" +
	"  HTTPS_PROXY, HTTP_PROXY, NO_PROXY       your proxy\n" +
	"  RTLY_PROXY_LOGIN                        1 gives an environment's setup your proxy's user and password,\n" +
	"                                          and so does proxy_login = true in rtly/config.toml\n" +
	"  TERM, WT_SESSION                        what the terminal can show\n" +
	"  PATH, CC, RATTLE_HOME, LOCALAPPDATA     to find programs, the compiler and Windows folders\n" +
	"  CI, GITHUB_ACTIONS, GITLAB_CI, CIRCLECI, BUILDKITE, TF_BUILD, JENKINS_URL\n" +
	"                                          whether this is CI\n" +
	"  GITHUB_STEP_SUMMARY, ACTIONS_ID_TOKEN_REQUEST_URL, ACTIONS_ID_TOKEN_REQUEST_TOKEN\n" +
	"                                          the job summary and publishing from GitHub Actions"

func helpCmd(args []string, stdout io.Writer, errlog *log.Logger) int {
	words := slices.DeleteFunc(slices.Clone(args), isHelpFlag)
	long := len(words) > 0 && words[0] == cmdHelp

	if long {
		words = words[1:]
		if len(args) == helpArgsMax && isHelpFlag(args[1]) {
			words = []string{cmdHelp}
		}
	}

	if len(words) == 0 {
		printHelp(stdout)

		return exitOK
	}

	if len(words) > 1 {
		errlog.Println(
			"rtly: help takes one command or topic, so this leaves out",
			strings.Join(words[1:], " "),
		)
	}

	if printTopic(stdout, words[0]) {
		return exitOK
	}

	entry, known := docFor(words[0])
	if !known {
		errlog.Println("rtly:", unknownMessage(words[0]))

		return exitUsage
	}

	if long {
		printCommandDetails(stdout, entry)
	} else {
		printCommandHelp(stdout, entry)
	}

	return exitOK
}

func printUsage(out io.Writer, entry *doc) {
	say.Printf(out, "%s\n\nUsage: %s\n\nExamples:\n", entry.summary, entry.usageLine())

	for _, example := range entry.examples {
		say.Printf(out, "  %s\n", example)
	}

	if strings.Contains(strings.Join(entry.examples, " "), "github.com/acme/") {
		say.Printf(out, "Names under github.com/acme are stand-ins for real ones.\n")
	}

	flags := flagLines(entry)
	if len(flags) > 0 {
		say.Printf(out, "\nFlags:\n%s\n", strings.Join(flags, "\n"))
	}
}

func printCommandHelp(out io.Writer, entry *doc) {
	printUsage(out, entry)
	say.Printf(out, "\nDetails: rtly help %s, or %s\n", entry.name, docsLink)
}

// printCommandDetails prints the shared paragraphs once, as topics, and points at them.
func printCommandDetails(out io.Writer, entry *doc) {
	printUsage(out, entry)

	var see []string

	notes := entry.notes
	if namesIn([]string{entry.name, subRequire}).first != 0 {
		see = append(see, "rtly help names")
	}

	for _, shared := range []struct{ text, topic string }{
		{wordsNote, topicTrust}, {tierNote, topicTrust}, {jsonNote(), topicJSON},
	} {
		if !strings.Contains(notes, shared.text) {
			continue
		}

		notes = strings.TrimSpace(strings.Replace(notes, shared.text, "", 1))
		if !slices.Contains(see, "rtly help "+shared.topic) {
			see = append(see, "rtly help "+shared.topic)
		}
	}

	for strings.Contains(notes, "\n\n\n") {
		notes = strings.ReplaceAll(notes, "\n\n\n", "\n\n")
	}

	if notes != "" {
		say.Printf(out, "\n%s\n", notes)
	}

	if len(see) > 0 {
		say.Printf(out, "\nSee also: %s\n", strings.Join(see, ", "))
	}

	say.Printf(out, "\nNetwork: %s\nFiles: %s\n", networkNote(entry.name), filesNote(entry.name))
	say.Printf(out, "\n%s\n", exitCodesFor(entry.name))
}

var usageFlag = regexp.MustCompile(
	`(?:^|[\s\[])(-o|--[a-zA-Z-]+)(?: (<[^>]+>|[^\[\]\s|<-][^\[\]\s|]*))?`,
)

func flagLines(entry *doc) []string {
	args := entry.args
	if entry.name == cmdKey {
		args += " [--yes] [--sign-with <key-file>]"
	}

	var lines, seen []string

	for _, found := range usageFlag.FindAllStringSubmatch(args, -1) {
		name, value := found[1], found[2]
		if slices.Contains(seen, name) {
			continue
		}

		seen = append(seen, name)

		text, own := flagTexts()[entry.name+" "+name]
		if !own {
			text = flagTexts()[name]
		}

		shown := strings.TrimSpace(name + " " + value)
		lines = append(lines, "  "+shown+strings.Repeat(" ", max(1, flagColumn-len(shown)))+text)
	}

	if quietable(entry.name) {
		lines = append(lines, "  -q, --quiet"+strings.Repeat(" ", flagColumn-len("-q, --quiet"))+
			"print only warnings and errors")
	}

	return lines
}

func flagTexts() map[string]string {
	texts := map[string]string{
		"--json":                    "print the result as JSON",
		"--bazelrc":                 "write the toolchain lines into this file, not MODULE.bazel",
		"--dry-run":                 "show what would happen and change nothing",
		"--dev":                     "for tests and tools only: users of your package do not get it",
		"add --to":                  "BUILD target that gets the dependency",
		"--depth":                   "show this many levels, 1 for direct dependencies only",
		"--no-dev":                  "leave out development dependencies",
		"--force":                   "go ahead over a file that changed or is not rtly's",
		"--offline":                 "ask nothing over the network and use what is saved here",
		flagLocalCompiler:           "use only a compiler you built, never Rattlery's toolchain",
		flagDownloadCompiler:        "allow the download of Rattlery's toolchain for this run",
		"--yes":                     "do not ask",
		"--no-env":                  "do not use the package's test environment",
		flagReport:                  "write a proof report as Markdown, JSON and SARIF",
		"--proofs":                  "build the libraries and programs, and leave out most test builds",
		"--all":                     "also sign out and delete settings and keys",
		"--bin":                     "the program to build when there are several",
		"new --bin":                 "start a program with src/main.rt, not a library",
		"--to":                      "folder for the program",
		"--list":                    "show what is installed",
		"--latest":                  "go to the newest version and rewrite the range",
		"--locked":                  "fail when rtly.lock is out of date (also --frozen)",
		"--check":                   "change nothing and fail when rtly.lock is out of date",
		"self --check":              "only say whether a newer release is out",
		"mcp --all":                 "every agent found, without asking",
		"publish --all":             "publish every package of the repository",
		"--fix":                     "move packages with a problem to a fixed version",
		flagFailOnWeaker:            "exit 8 when a contract got weaker or lost its proof",
		"audit " + flagFailOnWeaker: "with --calls, exit 8 on a call without a proved contract",
		"tidy --fix":                "remove the unused packages as rtly remove does",
		"override --remove":         "take the override of a package back",
		"--calls":                   "list the functions your code calls, and which are proved",
		"--claims":                  "claims file the signature covers",
		"diff --claims":             "compare two claims files without the hub",
		"--functions":               "search functions instead of packages",
		"info --functions":          "list the proofs of each function",
		"--readme":                  "print the README",
		"--limit":                   "show up to this many matches, 20 by default",
		"--ci":                      "also write the publish and test workflows",
		"--agents":                  "only write AGENTS.md for coding agents",
		"--update-ci":               "also replace pins that you or a bot changed",
		"--test":                    "with --ci, add the test workflow to a project that has a publish one",
	}
	maps.Copy(texts, publishingFlagTexts())

	return texts
}

func publishingFlagTexts() map[string]string {
	return map[string]string{
		"--name":            "package name",
		"--version":         "package version",
		"--description":     "one line about the package",
		"--keywords":        "up to 5 topic words",
		"--license":         "licence of the package",
		"--toolchain":       "hash of the Rattle toolchain",
		"--out":             "folder for the archive and claims",
		"--date":            "date of the change notice, for GPL-family licences",
		"--package":         "folder of the package inside dir",
		"--prebuilt":        "pack a finished build with no Rattle source",
		"--no-agents":       "leave out AGENTS.md",
		"--confirm":         "upload only when this is what was packed",
		"--archive":         "upload an archive made by rtly pack",
		"--folder":          "directory the archive was packed from",
		"--signature":       "signature made by rtly sign",
		"--public-key":      "public key to check the signature with",
		"--key":             "key file to sign with",
		"-o":                "where to write the signature",
		"--sign-with":       "registered key that signs the change",
		"--reason":          "why, shown next to the yank",
		"--successor":       "package to use instead",
		"--publish":         "fail when this machine cannot publish",
		"--remember":        "stay logged in on this device",
		"--stdio":           "talk over stdin and stdout, which it always does",
		"--clientProcessId": "written =<n>. Some editors add it, and it is not used",
	}
}

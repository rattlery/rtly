package main

import (
	"fmt"
	"io"
	"log"
	"slices"
	"strings"

	"github.com/rattlery/core/envfile"
	"github.com/rattlery/rtly/internal/assistants"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/lsp"
	"github.com/rattlery/rtly/internal/pack"
)

type exitRow struct {
	text string
	cmds []string
	code int
}

func row(code int, text string, cmds ...string) exitRow {
	return exitRow{cmds: cmds, text: text, code: code}
}

//nolint:funlen // one line per command
func exitTable() []exitRow {
	hub := []string{
		cmdSearch,
		cmdInfo,
		cmdDocs,
		cmdAdd,
		cmdInstall,
		cmdRun,
		cmdBuild,
		cmdTest,
		cmdCheck,
		cmdUpdate,
		cmdOutdated,
		cmdDiff,
		cmdFetch,
		cmdLock,
		cmdVendor,
		cmdPublish,
		cmdLogin,
		cmdLogout,
		cmdLink,
		cmdUnlink,
		cmdYank,
		cmdUnyank,
		cmdDeprecate,
		cmdUndeprecate,
		cmdAudit,
		cmdRecheck,
		cmdKey,
	}
	rest := []string{
		cmdOverride,
		cmdSearch,
		cmdInfo,
		cmdDocs,
		cmdAdd,
		cmdInstall,
		cmdRun,
		cmdBuild,
		cmdTest,
		cmdCheck,
		cmdUninstall,
		cmdCache,
		cmdDiff,
		cmdLogin,
		cmdLogout,
		cmdLink,
		cmdUnlink,
		cmdYank,
		cmdUnyank,
		cmdDeprecate,
		cmdUndeprecate,
		cmdRecheck,
		cmdUpdate,
		cmdVendor,
		cmdList,
		cmdLicenses,
		cmdKey,
		cmdWhoami,
		cmdCompletion,
		cmdNew,
		cmdSelf,
		cmdBump,
		cmdHelp,
		cmdInit,
		cmdPack,
		cmdSign,
		cmdClaims,
		cmdToolchain,
		cmdMCP,
		cmdLSP,
		cmdEditor,
	}

	return slices.Concat(exitRefusedRows(), []exitRow{
		row(exitUsage, "bad usage: wrong arguments, an unknown command or package spec, "+
			"or RTLY_HUB is not a valid hub address", rest...),
		row(
			exitUsage,
			"bad usage, an invalid RTLY_HUB, or no rtly.lock in this folder",
			cmdVerify,
			cmdFetch,
			cmdLock,
			cmdOutdated,
			cmdAudit,
			cmdRemove,
			cmdWhy,
			cmdTidy,
			cmdTree,
			cmdSBOM,
		),
		row(exitUsage, "bad usage, an invalid RTLY_HUB, or publishing was not confirmed",
			cmdPublish),
		row(
			exitVerify,
			"a download or its log proof failed verification",
			cmdAdd,
			cmdInstall,
			cmdRun,
			cmdBuild,
			cmdTest,
			cmdCheck,
			cmdInfo,
			cmdDocs,
			cmdUpdate,
			cmdOutdated,
			cmdFetch,
			cmdLock,
			cmdVendor,
			cmdRecheck,
		),
		row(exitVerify, "the release failed its signature or checksum", cmdSelf),
		row(
			exitVerify,
			"the hub's answer did not fit its signed log (the version may be live), "+
				"or the fetched Rattle toolchain failed its check",
			cmdPublish,
		),
		row(
			exitVerify,
			"a package failed verification",
			cmdVerify,
		),
		row(exitNetwork, "the hub could not be reached, was not a hub, was busy or had a problem, "+
			"or with --offline something could not be checked", cmdVerify),
		row(exitMissing, "a package in rtly.lock is not installed: run rtly fetch", cmdVerify),
		row(
			exitWeaker,
			"with --fail-on-weaker or fail_on_weaker: a contract got weaker or lost its proof",
			cmdDiff,
			cmdUpdate,
		),
		row(
			exitWeaker,
			"with --fail-on-weaker or fail_on_weaker: a call has no proved contract",
			cmdAudit,
		),
		row(exitVerify, "the release failed its log, signature or hash check", cmdToolchain),
		row(exitVerify, "the Rattle toolchain it fetched failed its log, signature or hash check",
			cmdClaims),
		row(
			exitNetwork,
			"the hub could not be reached, was not a hub, was busy or had a problem",
			hub...),
		row(
			exitNetwork,
			"the hub could not be reached, was not a hub, was busy or had a problem",
			cmdDoctor,
			cmdMCP,
		),
		row(exitNetwork, "the release could not be downloaded", cmdToolchain, cmdSelf),
		row(exitUnsupported, "this machine is not x86-64 Linux with AVX2", cmdToolchain),
		row(exitUnsupported, "this machine is not x86-64 Linux with AVX2, or bazel is not on PATH",
			cmdInstall, cmdRun, cmdBuild),
		row(
			exitUnsupported,
			"this machine is not x86-64 Linux with AVX2, or bazel, gcc or antt is missing",
			cmdTest,
			cmdCheck,
		),
		row(
			exitUnsupported,
			"re-checking is not possible: not x86-64 Linux, antt is not on PATH, "+
				"or for a Bazel version bazel, gcc or the Rattle workspace is missing",
			cmdRecheck,
		),
		row(exitCannotRun, "a claimed proof could not be checked, such as after a crash or the "+
			"time limit, and none that was checked failed", cmdRecheck),
		row(exitCannotRun, "the run was stopped before it finished", cmdCheck, cmdToolchain),
		row(exitCannotRun, "the run was stopped before it finished, or the package's environment "+
			"could not run its tests", cmdTest),
		row(
			exitUnsupported,
			"publishing is not possible: not x86-64 Linux, or a program the build needs, "+
				"such as bazel or gcc, is not on PATH",
			cmdPublish, cmdClaims, cmdDoctor, cmdInit,
		),
	})
}

func exitRefusedRows() []exitRow {
	return slices.Concat(exitRefusedRowsFirst(), otherRefusedRows(), toolRefusedRows())
}

func exitRefusedRowsFirst() []exitRow {
	return []exitRow{
		row(exitOK, "done"),
		row(exitRefused, "the hub refused, or the package or version does not exist", cmdAdd),
		row(
			exitRefused,
			"the hub refused, the package or version does not exist, or a claims file could not be read",
			cmdDiff,
		),
		row(exitRefused, "the hub refused, the package or version does not exist, "+
			"or rtly.lock could not be read", cmdFetch, cmdVendor, cmdVerify, cmdUpdate, cmdOutdated),
		row(
			exitRefused,
			"rtly.lock could not be read",
			cmdTree,
			cmdList,
			cmdLicenses,
			cmdSBOM,
			cmdTidy,
		),
		row(exitRefused, "the cache could not be read or cleaned", cmdCache),
		row(
			exitRefused,
			"the hub refused, rtly.lock could not be read, or with --check it is out of date",
			cmdLock,
		),
		row(exitRefused, "the hub refused, the login was denied, "+
			"or rattlery.json is missing, too big, unsafe or rejected", cmdPublish),
		row(
			exitRefused,
			"the hub refused, or the login was denied",
			cmdLogin,
			cmdLogout,
			cmdLink,
			cmdUnlink,
		),
		row(exitRefused, "the hub refused, the login was denied, "+
			"or the package or version does not exist", cmdYank, cmdUnyank, cmdDeprecate, cmdUndeprecate, cmdKey),
		row(
			exitRefused,
			"the hub refused, rtly.lock could not be read, or a locked package has a problem",
			cmdAudit,
		),
		row(
			exitRefused,
			"the hub refused, or the package or version does not exist",
			cmdInfo,
			cmdDocs,
		),
	}
}

func otherRefusedRows() []exitRow {
	return []exitRow{
		row(exitRefused, "a claimed proof did not reproduce, the result differs from "+
			"Rattlery's verdict, or the package or version does not exist", cmdRecheck),
		row(exitRefused, "the hub refused, there is no program, a file is in the way, "+
			"or the build failed", cmdInstall),
		row(
			exitRefused,
			"the hub refused, there is no program, or the build failed",
			cmdRun,
			cmdBuild,
		),
		row(exitRefused, "a proof, the build or a test failed", cmdTest),
		row(
			exitRefused,
			"a proof or the build failed, or rtly cannot say that every proof was checked",
			cmdCheck,
		),
		row(exitRefused, "no such installed package, or a file could not be removed", cmdUninstall),
		row(exitRefused, "the hub refused", cmdSearch),
		row(exitRefused, "a file could not be written", cmdOverride),
		row(exitRefused, "this device is not logged in", cmdWhoami),
		row(exitRefused, "there is no version to raise, or a file could not be read or written",
			cmdBump),
		row(
			exitRefused,
			"the package is not in rtly.lock, or rtly.lock could not be read",
			cmdRemove,
			cmdWhy,
		),
		row(exitRefused, "a detail is missing, a file could not be written, "+
			"or a different workflow file is in the way", cmdInit),
		row(exitRefused, "the folder already holds files or could not be written", cmdNew),
		row(
			exitRefused,
			"rtly cannot be replaced where it is installed, or not everything could be removed",
			cmdSelf,
		),
		row(
			exitRefused,
			"the project is unsafe, uses export-subst, or has no rattle_library at its root",
			cmdPack,
		),
		row(
			exitRefused,
			"the archive or key could not be read, or the signature could not be written",
			cmdSign,
		),
		row(exitRefused, "the claims could not be gathered, or the build did not prove the package",
			cmdClaims),
	}
}

func toolRefusedRows() []exitRow {
	return []exitRow{
		row(exitRefused, "the report could not be written", cmdDoctor),
		row(exitRefused, "the config of an AI agent could not be changed", cmdMCP),
		row(
			exitRefused,
			"a settings file of the editor was left alone or could not be written",
			cmdEditor,
		),
		row(exitRefused, "the editor's messages broke off, or it left without shutdown", cmdLSP),
		row(
			exitRefused,
			"the release does not exist, or the toolchain folder could not be written",
			cmdToolchain,
		),
	}
}

func exitCodesFor(name string) string {
	entry, known := docFor(name)
	lines := []string{"Exit codes:"}

	for _, item := range exitTable() {
		listed := item.cmds == nil || slices.Contains(item.cmds, name)
		if known && listed && slices.Contains(entry.exits, item.code) {
			lines = append(lines, fmt.Sprintf("  %d  %s", item.code, item.text))
		}
	}

	return strings.Join(lines, "\n")
}

type exitKind struct {
	name    string
	meaning string
	code    int
}

func exitKinds() []exitKind {
	return []exitKind{
		{code: exitOK, name: "", meaning: "done"},
		{
			code:    exitRefused,
			name:    "refused",
			meaning: "the hub refused, or what you asked for does not exist or could not be written",
		},
		{
			code:    exitUsage,
			name:    "usage",
			meaning: "bad usage, an invalid RTLY_HUB, or no rtly.lock for a command that needs one",
		},
		{
			code:    exitVerify,
			name:    "verify_failed",
			meaning: "a download, package or log proof failed verification",
		},
		{
			code:    exitNetwork,
			name:    "network",
			meaning: "the hub could not be reached, was busy or had a problem",
		},
		{
			code: exitUnsupported,
			name: "unsupported",
			meaning: "this machine cannot do it: not x86-64 Linux with AVX2, " +
				"or a program the command needs, such as bazel or gcc, is missing",
		},
		{
			code:    exitMissing,
			name:    "not_installed",
			meaning: "a package in rtly.lock is not installed: run rtly fetch",
		},
		{
			code: exitCannotRun,
			name: "cannot_run",
			meaning: "rtly recheck could not check every claimed proof, and none it checked failed, " +
				"or rtly test, check or toolchain std was stopped, " +
				"or rtly test's environment could not run the tests",
		},
		{
			code: exitWeaker,
			name: weakerKey,
			meaning: "you asked to fail on a weaker or unproved contract " +
				"(--fail-on-weaker or fail_on_weaker), and there is one",
		},
	}
}

func exitCodesText() string {
	kinds := exitKinds()
	lines := make([]string, 0, len(kinds)+1)
	lines = append(lines, "Exit codes:")

	for _, kind := range kinds {
		lines = append(lines, fmt.Sprintf("  %d  %s", kind.code, kind.meaning))
	}

	return strings.Join(lines, "\n")
}

const gateNote = "With --fail-on-weaker, or fail_on_weaker = true in rtly.toml, it exits 8 " +
	"when a contract got weaker or lost its proof. It is off unless you switch it on. " +
	"Everyone on a project with the setting needs an rtly that knows it."

const updateGateNote = gateNote + " update still writes the new versions, then exits 8, also with --dry-run."

func jsonNote() string {
	var names []string

	for _, kind := range exitKinds() {
		if kind.name != "" {
			names = append(names, kind.name)
		}
	}

	last := len(names) - 1

	return "--json prints one JSON object on stdout and everything else on stderr. A failure adds " +
		"error.code, error.message and error.exit. The codes are " + strings.Join(
		names[:last],
		", ",
	) +
		" and " + names[last] + ". A missing package is not_found (exit 1). " +
		"rtly audit uses problems_found when a locked package has a problem. " +
		"rtly add lists its packages under added, with already_present true on one that was there before."
}

func publishHelp() string {
	lines := make([]string, 0, len(pack.Fields()))

	for _, field := range pack.Fields() {
		lines = append(lines, fmt.Sprintf("  %-12s %s", field.Name, field.Holds))
	}

	return strings.Replace(publishFlow, "{{FIELDS}}", strings.Join(lines, "\n"), 1)
}

const claimPage = "https://rattlery.dev/claim"

const publishFlow = `How publishing works:
  1. rtly init writes rattlery.json at the project root: the package name (github.com/owner/name or
     gitlab.com/group/name) and its version.
  2. rtly publish checks the folder, lists the files it will upload and asks you to confirm.
     --yes skips the question, which is what CI wants. --dry-run lists the files, sizes, claims,
     warnings and problems on any system, without a login or a toolchain, and sends nothing.
     Both warn when a proved function's ensures is always true or says nothing about the result
     or a changed argument. The second is fine for a clause that only says for which inputs
     the function returns. Neither stops the publish.
  3. rtly proves who you are before the proof build: a GitHub device code on a laptop, the workflow's own
     identity in CI, so no secret sits in your repository. GitLab CI works the same way:
     rtly init --ci includes the hub's publish job in .gitlab-ci.yml.
     A gitlab.com name needs no link. To publish a github.com name from GitLab CI, first run
     rtly link gitlab <namespace> once.
  4. The hub countersigns the package, logs it and serves it.

rattlery.json holds these fields:
{{FIELDS}}

Publishing needs x86-64 Linux, and bazel on PATH for a package that builds with Bazel. rtly fetches
a missing Rattle toolchain. Run rtly doctor to check this machine.

To take over a package that Rattlery imported, publish its next version: https://rattlery.dev/claim

Example:
  rtly publish ./my-package
  Publish github.com/acme/widgets 1.2.0 with these 3 files? [y/N] y
`

const wordsNote = "Proof is what is claimed or was proved: Proved by publisher, Proved at import, Partial, " +
	"No proofs listed, Not checked or Failed. Trust is the tier min_tier compares: imported, signed, " +
	"ci-built or re-checked. " +
	"Re-check is Rattlery's own run: Re-checked (every claim proved again), " +
	"Re-checked: tests unevaluated (every claim proved again, tests did not pass there), Not all claims proved, " +
	"Claims passed, package Partial, " +
	"Re-check failed, Queued, Being re-checked now, Cannot be re-checked, Not re-checked or Not looked up.\n\n" +
	"search, add and update print these as one status per package, the strongest fact first. " +
	"Where the version is not re-checked in full, its tier follows in brackets. rtly info shows each on its own line."

const tierNote = "Tiers: imported (copied in, not submitted by its author), signed (uploaded by its author), " +
	"ci-built (built and signed in CI), re-checked (rebuilt by the checker) and " +
	"pinned (rtly.lock already names this exact archive). " +
	"Set min_tier in rtly.toml to the lowest tier you accept. With min_tier = \"re-checked\", rtly adds only " +
	"versions that Rattlery's own builder proved again. Versions already in rtly.lock keep working. " +
	"re-checked covers the claims a version lists, not the whole package. " +
	"rtly warns when the page shows Partial.\n\n" +
	"rtly warns about a disputed version and takes it. With refuse_disputed = true in rtly.toml, " +
	"add, update, fetch and verify refuse it instead."

const (
	maxDistance = 2
	minTypoWord = 5
)

const namesNote = "A package is named by its source address, " +
	"such as github.com/acme/widgets or gitlab.com/group/widgets. " +
	"Where only one package in rtly.lock ends in widgets, widgets alone names it. " +
	"name@version picks a version, and diff also takes name@old new."

const argsOwnerName = "<github.com/owner/name>"

const needPackage = "a package, such as github.com/acme/widgets"

type doc struct {
	name     string
	args     string
	summary  string
	need     string
	notes    string
	examples []string
	exits    []int
	hub      bool
}

const (
	cmdAdd    = "add"
	cmdRemove = "remove"

	cmdInstall   = "install"
	cmdUninstall = "uninstall"
	cmdUpdate    = "update"
	cmdDiff      = "diff"
	cmdFetch     = "fetch"
	cmdVendor    = "vendor"
	cmdVerify    = "verify"
	cmdSearch    = "search"
	cmdInfo      = "info"
	cmdDocs      = "docs"

	cmdTree     = "tree"
	cmdWhy      = "why"
	cmdOutdated = "outdated"
	cmdList     = "list"
	cmdLock     = "lock"
	cmdCache    = "cache"
	cmdLicenses = "licenses"
	cmdSBOM     = "sbom"

	maxSearchArgs  = 8
	cmdVersion     = "version"
	cmdHelp        = "help"
	cmdLogin       = "login"
	cmdLogout      = "logout"
	cmdLink        = "link"
	cmdUnlink      = "unlink"
	cmdYank        = "yank"
	cmdUnyank      = "unyank"
	cmdDeprecate   = "deprecate"
	cmdUndeprecate = "undeprecate"
	cmdAudit       = "audit"
	cmdRecheck     = "recheck"
	cmdKey         = "key"
	cmdDoctor      = "doctor"
	cmdInit        = "init"
	cmdPack        = "pack"
	cmdSign        = "sign"
	cmdPublish     = "publish"
	cmdClaims      = "claims"
	cmdMCP         = "mcp"
	cmdLSP         = lsp.ServerCommand
	cmdToolchain   = "toolchain"
	wordInstall    = "install"
	wordPin        = "pin"
	moduleFile     = "MODULE.bazel"
	argsJSON       = "[--json]"
	argsOffline    = "[--json] [--offline]"
	argsAdd        = "<github.com/owner/name[@version|@range]>... [--to //folder:target] " +
		"[--dev] [--dry-run] " + argsOffline
	cmdWhoami     = "whoami"
	cmdCompletion = "completion"
	cmdNew        = "new"
	cmdSelf       = "self"
)

func docs() []doc {
	return slices.Concat(
		packageDocs(),
		[]doc{removeDoc(), tidyDoc(), overrideDoc()},
		installDocs(),
		dependencyDocs(),
		hubDocs(),
		noticeDocs(),
		keyDocs(),
		toolDocs(),
		[]doc{packDoc(), signDoc()},
		searchDocs(),
		[]doc{
			infoDoc(),
			docsDoc(),
			recheckDoc(),
			toolchainDoc(),
			vendorDoc(),
			whoamiDoc(),
			completionDoc(),
			newDoc(),
			selfDoc(),
			bumpDoc(),
		},
	)
}

func installDocs() []doc {
	return []doc{
		{
			name: cmdInstall,
			args: "<github.com/owner/name> [--bin <name>] [--to <dir>] [--force] [--local-compiler] " +
				"[--download-compiler] | --list [--offline]",
			need:    needPackage,
			summary: "build a package's program and put it in your bin folder",
			examples: []string{
				"rtly install github.com/acme/widgets",
				"rtly install --list",
			},
			exits: []int{0, 1, 2, 3, 4, 5},
			notes: "Fetches and checks the package as rtly add does, then builds its program " +
				"with the Rattle toolchain and Bazel. It needs x86-64 Linux, bazel and gcc. " +
				"The program goes to --to, or else RTLY_INSTALL, or else ~/.local/bin. " +
				"Run it again to update. A package with several programs lists them: pick one with --bin. " +
				"One in a test, example or benchmark folder is taken only with --bin when there is another. " +
				"A file rtly did not put there is replaced only with --force.",
			hub: true,
		},
		{
			name: cmdRun,
			args: "[<github.com/owner/name> | <folder>] [--bin <name>] [--offline] [--local-compiler] " +
				"[--download-compiler] [-- <args>...]",
			need:    needPackage,
			summary: "build and run your project's program, or a package's (x86-64 Linux)",
			examples: []string{
				"rtly run",
				"rtly run -- world",
				"rtly run github.com/acme/widgets",
				"rtly run github.com/acme/widgets@1.2.0 -- --verbose input.txt",
			},
			exits: []int{0, 1, 2, 3, 4, 5},
			notes: "With no package it builds and runs a program of your own project, with your own Bazel settings. " +
				folderMeans +
				"For a package it fetches and checks it as rtly install does, on every run. " +
				"It needs x86-64 Linux, and bazel and gcc for the first run of a version, which builds it. " +
				"Later runs start the same build. Everything after -- goes to the program. " +
				"Its input, output and exit code are its own, and what rtly says goes to standard error. " +
				"The codes below are for when the program did not start. " +
				"A package with several programs lists them: pick one with --bin.",
			hub: true,
		},
		buildDoc(),
		testDoc(),
		{
			name:    cmdUninstall,
			args:    argsOwnerName + " [--force]",
			need:    needPackage,
			summary: "remove the programs rtly install put there",
			examples: []string{
				"rtly uninstall github.com/acme/widgets",
				"rtly uninstall github.com/acme/widgets --force",
			},
			exits: []int{0, 1, 2},
			notes: "A program that changed since it was installed is kept, unless you pass --force. " +
				"rtly install --list shows what is installed.",
			hub: false,
		},
	}
}

func removeDoc() doc {
	return doc{
		name:    cmdRemove,
		args:    argsOwnerName + "... [--json] [--offline]",
		need:    "a package in rtly.lock",
		summary: "remove packages from rtly.lock and .rtly/pkgs",
		examples: []string{
			"rtly remove github.com/acme/widgets",
			"rtly remove github.com/acme/widgets github.com/acme/gadgets",
		},
		exits: []int{0, 1, 2},
		notes: "In a folder with MODULE.bazel it also removes the bazel_dep line " +
			"and takes the package out of the plain deps lists of your BUILD files. It names the BUILD lines " +
			"that still use it. A package that was held " +
			"above its range goes back into it, and rtly prints every version that moved.\n\n" + jsonNote(),
		hub: false,
	}
}

const rangeNote = "A range such as ^1.2, ~1.2.3 or \">=1.0 <2\" is kept in rtly.toml and limits rtly update. " +
	"Quote it: ^ and < mean something to some shells. An exact version is kept too, as =1.2.0."

const highestNote = "rtly.lock holds one version of each package: the highest one asked for, as Bazel does. " +
	"An exact pin in rtly.toml stays, and rtly then writes a single_version_override into MODULE.bazel " +
	"so that Bazel builds the pinned version. rtly warns and names every side that does not fit."

func packageDocs() []doc {
	return append(packageDocsFirst(), lockDocs()...)
}

const toNote = "A rattle_test can have no deps, so --to on one writes into the test_deps of the library it tests. " +
	"Only plain lists are edited. With --dev only --to writes into a BUILD file. " +
	"A --to that names no target changes nothing. " +
	"One that cannot be done for another reason, such as deps = DEPS, still adds the package and exits 1.\n\n"

//nolint:funlen // one entry per command
func packageDocsFirst() []doc {
	return []doc{
		{
			name:    cmdAdd,
			args:    argsAdd,
			need:    needPackage,
			summary: "add a package to rtly.lock and install it",
			examples: []string{
				"rtly add github.com/acme/widgets@1.2.0",
				"rtly add github.com/acme/widgets github.com/acme/gadgets",
				`rtly add "github.com/acme/widgets@^1.2"`,
				"rtly add --dry-run github.com/acme/widgets",
				"rtly add --dev github.com/acme/testkit",
				"rtly add github.com/acme/widgets --to //:app",
			},
			exits: []int{0, 1, 2, 3, 4},
			notes: "Without a version it takes the newest one. With several names it adds all of them or none. " +
				"--dry-run says the same and changes nothing in the project.\n\n" +
				"In a Bazel project --to puts the package in the deps of that target. With one library in the " +
				"package and one Rattle target in the project, rtly add does so without it. " +
				toNote + buildAddNote +
				"--dev is for tests and tools: MODULE.bazel gets dev_dependency = True, and people who use your " +
				"package do not get it. In a folder without MODULE.bazel it writes one. " +
				"Adding the same package without --dev makes it a normal dependency. " +
				"An rtly older than this flag still lists it for users when it publishes.\n\n" + rangeNote +
				"\n\n" + tierNote +
				"\n\nIn a folder with MODULE.bazel it also adds or updates the bazel_dep line for the package, " +
				"makes sure .bazelrc lists the Rattlery registry and the Bazel Central Registry, " +
				"and keeps .rtly out of //... with a line in .bazelignore. " + bazelCacheNote +
				"\n\n" + highestNote + "\n\n" + jsonNote(),
			hub: true,
		},
		{
			name: cmdDiff,
			args: "<github.com/owner/name> <old> <new> [--json] [--fail-on-weaker]" +
				" | --claims <base.json> <head.json> [--json] [--offline]",
			need:    "a package and two versions, such as github.com/acme/widgets 1.1.0 1.2.0",
			summary: "show the contract and claim changes between two versions",
			examples: []string{
				"rtly diff github.com/acme/widgets 1.1.0 1.2.0",
				"rtly diff --claims base.json head.json --json",
			},
			exits: []int{0, 1, 2, 4, 8},
			notes: "Lines marked ! are weaker: a property that was proved and is now missing, assumed or failed, " +
				"more holes or axioms, a new unproved module, or a contract text that changed. " +
				"A function whose path only gained or lost modules is listed as moved, which is not weaker, " +
				"where the source of the newer version shows the old path is gone. " +
				"With --claims there is no source, so nothing is listed as moved. " +
				"The claims are the publisher's, except for imports, where Rattlery reads them " +
				"from source. --json prints the changes as JSON. " +
				"--claims compares two files written by rtly claims --json, without the hub. " + gateNote,
			hub: true,
		},
		{
			name:     cmdFetch,
			args:     "[--locked] [--offline] [--json]",
			need:     "",
			summary:  "install every package listed in rtly.lock",
			examples: []string{"rtly fetch", "rtly fetch --locked", "rtly fetch --offline"},
			exits:    []int{0, 1, 2, 3, 4},
			notes: fetchNote + "\n\nIn a folder with MODULE.bazel: " + bazelCacheNote +
				"\n\nUse --locked (or --frozen) in CI: it fails, and leaves rtly.lock alone, " +
				"when rtly.lock does not match rtly.toml and the packages' manifests." + "\n\n" + tierNote + "\n\n" + jsonNote(),
			hub: true,
		},
	}
}

func lockDocs() []doc {
	return []doc{
		{
			name:     cmdLock,
			args:     "[--check] [--json] [--offline]",
			need:     "",
			summary:  "make rtly.lock match rtly.toml without moving other versions",
			examples: []string{"rtly lock", "rtly lock --check"},
			exits:    []int{0, 1, 2, 3, 4},
			notes: "Adds what rtly.toml or a manifest needs, moves a version only when it is outside its range, " +
				"and drops what nothing needs. rtly update is the command that moves to newer versions. " +
				"--check changes nothing and fails when rtly.lock is out of date. It asks the signed log " +
				"too, and says when it cannot." +
				"\n\n" + highestNote + "\n\n" + jsonNote(),
			hub: true,
		},
		{
			name: cmdVerify, args: argsOffline, need: "",
			summary:  "check installed packages against rtly.lock and the hub",
			examples: []string{"rtly verify", "rtly verify --json"},
			exits:    []int{0, 1, 2, 3, 4, 6},
			notes: "Reads rtly.lock and .rtly/pkgs, and changes no package. " +
				"It saves the log state it has seen in .rtly. " +
				"It fails when rtly.toml names a package that rtly.lock lacks.\n\n" + jsonNote(),
			hub: true,
		},
	}
}

const cacheNote = "A bare rtly cache is rtly cache info. RTLY_CACHE moves the download cache. " +
	"info and clean cover the download cache, the programs rtly run built, the Bazel cache " +
	"and ~/.cache/rtly/std. In the download cache clean removes only the files rtly wrote. " +
	"It removes all of the Bazel cache and of ~/.cache/rtly/std.\n\n" +
	"The Bazel cache, " + bazel.CacheShown + ", is where rtly run, build and install keep what " +
	"they proved. claims, publish and recheck do not read it. ~/.cache/rtly/std holds the proved " +
	"standard library and what the builds that used it put there.\n\n"

const (
	buildAddNote  = "It says when a package runs commands when you build or uses code that is not Rattle. "
	buildMoveNote = " It also warns about a build command or code in another language that is new " +
		"or changed. Those lines do not count for --fail-on-weaker."
)

func dependencyDocs() []doc {
	return append(dependencyDocsFirst(), graphDocs()...)
}

func dependencyDocsFirst() []doc {
	return []doc{
		{
			name:    cmdUpdate,
			args:    "[github.com/owner/name]... [--latest] [--dry-run] [--fail-on-weaker] [--json] [--offline]",
			need:    "",
			summary: "move locked packages to newer versions and warn of weaker contracts",
			examples: []string{
				"rtly update",
				"rtly update --dry-run",
				"rtly update --latest github.com/acme/widgets",
			},
			exits: []int{0, 1, 2, 3, 4, 8},
			notes: "Before it installs, it compares the claims of both versions and warns when a property " +
				"that was proved is no longer proved or a contract changed. rtly diff shows the detail. " +
				"--dry-run lists what would change and installs nothing. A package with a range in rtly.toml " +
				"stays inside it. --latest goes to the newest version and rewrites the range. " +
				"An exact pin such as =1.2.0 stays exact. A package that only other packages need stays at the version " +
				"they ask for unless you name it." + buildMoveNote + "\n\n" + updateGateNote + "\n\n" + jsonNote(),
			hub: true,
		},
		{
			name:     cmdOutdated,
			args:     "[github.com/owner/name] [--json]",
			need:     "",
			summary:  "list packages in rtly.lock that have a newer version",
			examples: []string{"rtly outdated", "rtly outdated --json"},
			exits:    []int{0, 1, 2, 3, 4},
			notes: "Shows each package's version, the newest one (and the newest its range allows), " +
				"direct or not, and whether the newer version weakens a contract. A yanked or deprecated " +
				"locked version is listed too. A name shows that package only. It changes nothing. " +
				"--json prints the rows as JSON.",
			hub: true,
		},
		{
			name:     cmdList,
			args:     argsOffline,
			need:     "",
			summary:  "list the packages in rtly.lock with version, kind and licence",
			examples: []string{"rtly list", "rtly list --json"},
			exits:    []int{0, 1, 2},
			notes: "The licence comes from the rattlery.json of each installed package, so run rtly fetch first." +
				"\n\n" + jsonNote(),
			hub: false,
		},
		{
			name:     cmdCache,
			args:     "[dir|info|clean] [--json]",
			need:     "dir, info or clean",
			summary:  "show or empty the download and Bazel caches and what rtly run built",
			examples: []string{"rtly cache", "rtly cache clean"},
			exits:    []int{0, 1, 2},
			notes:    cacheNote + jsonNote(),
			hub:      false,
		},
	}
}

func graphDocs() []doc {
	return []doc{
		{
			name:     cmdLicenses,
			args:     argsOffline,
			need:     "",
			summary:  "list the licences of every package in rtly.lock",
			examples: []string{"rtly licenses", "rtly licenses --json"},
			exits:    []int{0, 1, 2},
			notes: "The licence comes from the rattlery.json of each installed package, so run rtly fetch first." +
				"\n\n" + jsonNote(),
			hub: false,
		},
		{
			name:     cmdSBOM,
			args:     argsOffline,
			need:     "",
			summary:  "print a CycloneDX bill of materials of rtly.lock",
			examples: []string{"rtly sbom", "rtly sbom > sbom.cdx.json"},
			exits:    []int{0, 1, 2},
			notes: "CycloneDX 1.6 as JSON, with each package's hash, licence and dependencies. " +
				"--json is accepted and changes nothing.",
			hub: false,
		},
		{
			name:    cmdTree,
			args:    "[--depth <n>] [--no-dev] [--json] [--offline]",
			need:    "",
			summary: "show the dependency tree of the packages in rtly.lock",
			examples: []string{
				"rtly tree",
				"rtly tree --depth 1",
				"rtly tree --no-dev",
				"rtly tree --json",
			},
			exits: []int{0, 1, 2},
			notes: "Direct dependencies are the ones listed in the dependencies line of rtly.toml, which rtly add keeps. " +
				"Without that line, every package that no other package needs counts as direct. " +
				"The links come from the rattlery.json of each installed package, so run rtly fetch first. " +
				"--depth 1 shows the direct dependencies only, --depth 2 also what they need. " +
				"--no-dev leaves out what rtly add --dev added, and what only that needs. " +
				"--json prints the packages and what each needs as JSON.",
			hub: false,
		},
		{
			name:    cmdWhy,
			args:    argsOwnerName + " [--json] [--offline]",
			need:    needPackage,
			summary: "show why a package is in rtly.lock",
			examples: []string{
				"rtly why github.com/acme/widgets",
				"rtly why github.com/acme/widgets --json",
			},
			exits: []int{0, 1, 2},
			notes: "Prints every chain of dependencies from a direct dependency to the package. " +
				"--json prints the chains as JSON.",
			hub: false,
		},
	}
}

func searchDocs() []doc {
	return []doc{
		{
			name:    cmdSearch,
			args:    "<words> [--functions] [--limit N] [--json] [--offline]",
			need:    "a word to search for, such as json",
			summary: "search the packages on the hub",
			examples: []string{
				"rtly search semver",
				"rtly search json --limit 100",
				"rtly search --functions sorted",
			},
			exits: []int{0, 1, 2, 4},
			notes: "Prints name, newest version and description for each match, then the proof, trust and re-check " +
				"words the site uses, and for a deprecated package the owner's message. " +
				"It shows 20 matches, and --limit N shows up to N. " +
				"--json prints the same as JSON.\n\n" +
				"--functions searches the functions of published packages instead and prints each one's " +
				"package, version, name, signature, contract and proof status.\n\n" + wordsNote,
			hub: true,
		},
	}
}

func whoamiDoc() doc {
	return doc{
		name:     cmdWhoami,
		args:     "",
		need:     "",
		summary:  "show the login remembered on this device",
		examples: []string{"rtly whoami"},
		exits:    []int{0, 1, 2},
		notes:    "Reads the system keychain and asks the hub nothing. Exits 1 when this device is not logged in.",
		hub:      false,
	}
}

func completionDoc() doc {
	return doc{
		name:    cmdCompletion,
		args:    "<bash|zsh|fish|powershell>",
		need:    "a shell: bash, zsh, fish or powershell",
		summary: "print a tab-completion script for your shell",
		examples: []string{
			"source <(rtly completion bash)", "rtly completion fish | source",
			"rtly completion powershell | Out-String | Invoke-Expression",
		},
		exits: []int{0, 2},
		notes: "Completes command names, flags and the packages in rtly.lock. " +
			"Add the line to your shell profile: the script asks rtly for the words as you type.",
		hub: false,
	}
}

const folderMeans = "<folder>, or else the folder you are in, picks the programs in it and below it: " +
	"one with none of its own takes those of the project. "

func buildDoc() doc {
	return doc{
		name:    cmdBuild,
		args:    "[<folder>] [--bin <name>] [--offline] [--local-compiler] [--download-compiler]",
		need:    "",
		summary: "build your project's programs into executable files",
		examples: []string{
			"rtly build",
			"rtly build ./myapp --bin myapp",
		},
		exits: []int{0, 1, 2, 3, 4, 5},
		notes: "Builds the programs (rattle_binary) of your project with your own Bazel settings, " +
			"and prints where each executable file is, under bazel-bin. " + folderMeans +
			"It needs x86-64 Linux, bazel and gcc. A missing dependency is fetched first, " +
			"as rtly fetch does. For a library, rtly test builds and tests it.",
		hub: true,
	}
}

func testDoc() doc {
	return doc{
		name:     cmdTest,
		args:     "[<folder>] [--no-env] [--offline] [--local-compiler] [--download-compiler] [--json] [-- <args>...]",
		need:     "",
		summary:  "run your project's tests and check its proofs",
		examples: []string{"rtly test", "rtly test -- --test_filter=round_trip"},
		exits:    []int{0, 1, 2, 3, 4, 5, 7},
		notes: "Works from any folder of a project. In a Bazel project it runs bazel test //... " +
			"with your own Bazel settings and cache, else antt check. Everything after -- goes to bazel " +
			"or antt, whose output is then shown in full, and a target such as //:a_test runs alone. " +
			"It names the Rattle targets whose proofs are switched off. A project without tests exits 0. " +
			"It needs x86-64 Linux, and bazel and gcc in a Bazel project. " +
			"A missing dependency is fetched first, as rtly fetch does.\n" +
			"A package with " + envfile.Path + " has its tests run in the image it names, " +
			"with Docker or Podman, after its setup commands, which the package wrote. " +
			"Setup can reach the internet, this machine's services and your local network. " +
			"--no-env, --offline or arguments after -- run them here instead.",
		hub: true,
	}
}

func checkDoc() doc {
	return doc{
		name: cmdCheck,
		args: "[<folder>] [--proofs] [--local-compiler] [--download-compiler] [--json] [--report] " +
			"[-- <args>...]",
		need:     "",
		summary:  "build your project and check its proofs, without running tests",
		examples: []string{"rtly check", "rtly check -- //:mylib"},
		exits:    []int{0, 1, 2, 3, 4, 5, 7},
		notes: "The quick answer while you work, from any folder of a project: bazel build //... " +
			"with your own Bazel settings and cache, else antt check. It needs no rattlery.json and " +
			"names the Rattle targets whose proofs are switched off. It exits 1 unless it can say that " +
			"every proof was checked, so also after your own Bazel options, except --jobs, -k, " +
			"--keep_going, --verbose_failures, --show_result, --color, --curses, --noshow_progress " +
			"and --disk_cache. A target such as lib:a_lib is read from the folder you are in.\n" +
			"--report writes a proof report into .rtly/report as report.md, report.json and " +
			"report.sarif, also when the check fails.\n" +
			"--proofs builds the libraries and programs and leaves out the tests, so it is quicker and " +
			"says nothing about code only tests compile. A crate's own theorem check of its test " +
			"build still runs.\n" +
			"To see what a publish would claim, run rtly claims. " +
			"It needs x86-64 Linux.",
		hub: true,
	}
}

func newDoc() doc {
	return doc{
		name:    cmdNew,
		args:    "<name | github.com/owner/name> [--bin] [--license L] [--no-agents] [--download-compiler] [--json]",
		need:    "a name, such as myapp or github.com/acme/widgets",
		summary: "start a new project or package in a folder named after it",
		examples: []string{
			"rtly new myapp",
			"rtly new myapp --bin",
			"rtly new github.com/acme/widgets",
			"rtly new github.com/acme/widgets --license MIT",
		},
		exits: []int{0, 1, 2},
		notes: "A plain name starts a project that uses packages. It can be published later with rtly init. " +
			"It writes MODULE.bazel, BUILD.bazel, " +
			"a function with a proved contract in src/lib.rt, proofs/Lib.antt, .bazelrc, .bazelignore, " +
			".bazelversion, .gitignore and AGENTS.md, which --no-agents leaves out. " +
			"To build it, rtly new links an installed toolchain, else run rtly toolchain install there. " +
			"With no compiler it installs one where the download is allowed, and a terminal is asked first. " +
			"With --bin, a plain name starts a program instead: src/main.rt with a proved function, " +
			"run with rtly run and built with rtly build.\n\n" +
			"A GitLab project is named gitlab.com/group/widgets.\n\n" +
			"For a package it writes MODULE.bazel, BUILD.bazel, a function with a proved contract and a test in src/lib.rt, " +
			"proofs/Lib.antt, .bazelrc, .gitignore, README.md and rattlery.json " +
			"for version 0.1.0 under Apache-2.0, or the licence --license names: in a terminal it asks. " +
			"Also writes AGENTS.md, which tells a coding agent how to build, " +
			"prove, test and publish the package: --no-agents leaves it out. Works offline. " +
			"Refuses a folder that already holds files.",
		hub: false,
	}
}

func agentIDs() string {
	agents := assistants.Agents()
	ids := make([]string, 0, len(agents))

	for _, agent := range agents {
		ids = append(ids, agent.ID)
	}

	return strings.Join(ids, ", ")
}

func selfDoc() doc {
	return doc{
		name:    cmdSelf,
		args:    cmdUpdate + " [--check] | " + cmdInstall + " | " + cmdUninstall + " [--yes] [--all]",
		need:    "update, as in rtly self update",
		summary: "update or remove rtly, or install it on Windows",
		examples: []string{
			"rtly self update",
			"rtly self update --check",
			"rtly self install",
		},
		exits: []int{0, 1, 2, 3, 4},
		notes: "On Windows, install rtly with winget install Rattlery.rtly, or else with " +
			"irm https://rattlery.dev/install.ps1 | iex in PowerShell. winget can lag behind a release, " +
			"and rtly self update gets the newest.\n\n" +
			"--check only says whether a newer release is out. rtly self-update is the same as rtly self update. " +
			"Downloads the newest release for this machine and checks the signature on its checksums " +
			"and the archive against them before it replaces the program. " +
			"It refuses when rtly sits where it cannot be written, or when Homebrew installed it, and then says " +
			"how to update. It replaces a copy from Scoop or Chocolatey and names the command that " +
			"keeps their records right. RTLY_RELEASES points it at another release address.\n\n" +
			"On Windows, self install copies this rtly to %LOCALAPPDATA%\\rtly\\bin (RTLY_INSTALL changes it), " +
			"adds that folder to your user PATH unless RTLY_NO_MODIFY_PATH is 1, and lists rtly in Installed apps " +
			"and winget. self uninstall removes all three and keeps your settings and keys, " +
			"unless --all is given. Neither asks anything or needs admin rights. " +
			"self update also lists an unlisted copy in %LOCALAPPDATA%\\rtly\\bin.\n\n" +
			"On Linux and macOS, self uninstall lists and asks before it removes rtly, its toolchains, workspaces " +
			"and links in ~/.rattle and the download cache, and then names what it left. It keeps your settings, " +
			"keys and sign-in unless --all is given. --yes answers for scripts.",
		hub: false,
	}
}

func infoDoc() doc {
	return doc{
		name:    cmdInfo,
		args:    "<github.com/owner/name[@version]> [--functions] [--json] [--offline]",
		need:    needPackage,
		summary: "show what a package version is, needs and proves",
		examples: []string{
			"rtly info github.com/acme/widgets",
			"rtly info github.com/acme/widgets@1.2.0",
		},
		exits: []int{0, 1, 2, 3, 4},
		notes: "Checks the version against the signed log and installs nothing. Dependencies come from the " +
			"hub's Bazel registry. " +
			"It also says which build commands and code in other languages the package holds. It shows " +
			"the hub's reading. Without one it reads the installed copy, else an archive already in " +
			"the cache. It downloads no archive for this, and says nothing when it has neither. " +
			"Shows the deprecation, description, licence, versions, dependencies, proofs, re-check result " +
			"and links, which apart from the log check are what " +
			"the hub says. An imported version also shows its origin, and " +
			"--functions lists the proofs of each function with a contract. " +
			"--json prints the result as JSON.\n\n" + wordsNote + "\n\n" + tierNote,
		hub: true,
	}
}

func docsDoc() doc {
	return doc{
		name:    cmdDocs,
		args:    "<github.com/owner/name[@version]> [item] [--readme] [--json] [--offline]",
		need:    needPackage,
		summary: "show a package's functions, types and README",
		examples: []string{
			"rtly docs github.com/acme/widgets",
			"rtly docs github.com/acme/widgets parse",
			"rtly docs github.com/acme/widgets --readme",
		},
		exits: []int{0, 1, 2, 3, 4},
		notes: "Lists what the hub knows of the package, grouped by library and module, with signatures " +
			"and proof status. With an item (a function, type, module or library) it prints the signature, " +
			"its contract and its doc text. A very long list shows names only. " +
			"--readme prints the README. The text is the publisher's. --json prints the result as JSON. " +
			"--offline repeats what you read here before.",
		hub: true,
	}
}

func recheckDoc() doc {
	return doc{
		name:     cmdRecheck,
		args:     "<github.com/owner/name[@version]> [--json] [--no-env] [--local-compiler] [--download-compiler]",
		need:     needPackage,
		summary:  "prove a published version's claims again on this machine and compare with Rattlery",
		examples: []string{"rtly recheck github.com/acme/widgets@1.2.0"},
		exits:    []int{0, 1, 2, 3, 4, 5, 7},
		notes: "Without a version it takes the latest and says which. Fetches the version through the signed log, " +
			"runs antt or Bazel on it and prints each " +
			"claimed property with the status it reproduced, after checking the claims against the log. " +
			"Then it compares the result with the re-check Rattlery logged, if there is one, and " +
			"names each property that differs, and the compiler hash of this machine and of Rattlery. " +
			"A claim without a statement that fits a proved property and an unproved one is not " +
			"proved, and it says which. --json prints each claim as JSON. " +
			"Where every proof passes and tests do not, the claims count as reproduced and it names those tests. " +
			"It exits 1 when a claimed proof does not reproduce or the result differs from " +
			"Rattlery's, 7 when a claimed proof could not be checked, and 3 when the log " +
			"holds a re-check whose verdict the hub does not serve intact. It runs the package's " +
			"proofs with the installed toolchain on this " +
			"machine, and that run is not sandboxed. Needs x86-64 Linux with antt on PATH. A version " +
			"that builds with Bazel needs bazel and gcc on PATH. A missing Rattle toolchain is " +
			"fetched first. " +
			"A Bazel version builds the Rattle standard library and the proofs, which usually takes " +
			"about 10 minutes and needs about 10 GB of disk and 10 GB of memory. " +
			"A version with " + envfile.Path + " also has its tests run in that environment, " +
			"with Docker or Podman, after its setup commands, which the package wrote. " +
			"Setup can reach the internet, this machine's services and your local network. " +
			"--no-env skips that.",
		hub: true,
	}
}

func packDoc() doc {
	return doc{
		name: cmdPack,
		args: "--out <folder> --name github.com/owner/name --version V " +
			"--description T [--keywords a,b] --license L --toolchain H " +
			"[--date D] [--package folder] [--prebuilt] [dir]",
		need:    "",
		summary: "write archive.tar.gz and claims.json for the project in dir without building it",
		examples: []string{
			"rtly pack --out bundle --name github.com/acme/widgets --version 1.0.0 --description Widgets " +
				"--license MIT --toolchain sha256:<hash> src",
		},
		exits: []int{0, 1, 2},
		notes: "Works offline, runs no build and no git. Needs every field as a flag. " +
			"The claims say assumed, not proved, since no build ran. " +
			"It picks the libraries to claim as the hub does. " +
			"Packs a copy of dir, so dir is not changed. " +
			"Leaves a packed bundle in the --out folder out of the archive: archive.tar.gz, claims.json " +
			"and a .sig file of rtly sign beside them. It says so. " +
			"Leaves out WORKSPACE and REPO.bazel at the root, and MODULE.bazel when git ignores it. " +
			"Refuses a project with export-subst in .gitattributes. " +
			"A GPL-family licence needs --date, and the archive then holds an IMPORTED change notice. " +
			"--prebuilt marks a tree that holds a finished build and no Rattle source to check: " +
			"it skips the source check and writes empty claims. " +
			"Sets no size limit: the hub refuses an archive over its own limit when you publish.",
		hub: false,
	}
}

func signDoc() doc {
	return doc{
		name:    cmdSign,
		args:    "<archive> [--claims <file>] [--key <file>] -o <signature-file>",
		need:    "an archive file",
		summary: "sign an archive with your owner key, offline",
		examples: []string{
			"rtly sign bundle/archive.tar.gz -o bundle/owner.sig",
			"rtly sign bundle/archive.tar.gz --key owner.key -o bundle/owner.sig",
		},
		exits: []int{0, 1, 2},
		notes: "Writes the signature rtly publish --signature uploads, so CI can publish a package " +
			"that requires an owner key without the key ever leaving your machine. " +
			"The key is the file from rtly key new, or --key, or the path in RTLY_KEY. " +
			"The name and version come from the archive's rattlery.json, and are printed. " +
			"The claims file (default: claims.json next to the archive, or --claims) must exist, " +
			"and the signature covers its exact bytes. " +
			"The file given to -o must not exist yet. Works offline on any system. " +
			"The signature binds the name, the version and the archive's uncompressed tar, " +
			"so sign again for every version.",
		hub: false,
	}
}

func publishDoc() doc {
	return doc{
		name: cmdPublish,
		args: "[--all] [--yes] [--confirm name@version] [--dry-run] [--json] [dir] | --archive <file> " +
			"[--claims <file>] [--signature <file>] [--public-key <file>] [--folder <dir>] [--local-compiler] " +
			"[--download-compiler]",
		need:    "",
		summary: "sign and publish the project in dir (default: here)",
		examples: []string{
			"rtly publish", "rtly publish --dry-run",
			"rtly publish --archive bundle/archive.tar.gz --signature bundle/owner.sig",
		},
		exits: []int{0, 1, 2, 3, 4, 5},
		notes: "Reads rattlery.json in dir.\n\n" + publishHelp() + "\n" +
			"A failed proof or build stops the publish. A failed test only warns when every proof passed.\n" +
			"--confirm uploads only when that is the name and version packed, and --dry-run warns when it is not.\n" +
			"A publish and its dry run warn when a packed bundle is among the files: archive.tar.gz, claims.json " +
			"and its signature.\n" +
			"--all publishes every folder of the repository that has MODULE.bazel and rattlery.json, " +
			"each after those it needs, skips versions already published and asks once. " +
			"Where one fails, those that need it are skipped. A failed log check or Ctrl-C stops the run. " +
			"--dry-run shows the order. With --all, --confirm takes every name@version, separated by commas.\n" +
			"--archive uploads a finished archive from rtly pack as it is, with no build, no prompt and on any system. " +
			"The name and version come from its rattlery.json, and it is never signed on this machine. " +
			"--claims names the claims file (default: claims.json next to the archive). " +
			"--signature uploads a signature made offline by rtly sign, " +
			"for a package that requires an owner key. " +
			"It uploads the claims file the signature covered, and checks the signature against the archive and claims first " +
			"when it knows your public key (from --public-key, or your owner key file). " +
			"--folder says which directory the archive was packed from, so the package page can link to it. " +
			"The folder is taken as it would be for a publish from that directory.\n" +
			"--claims, --signature, --public-key and --folder need --archive.",
		hub: false,
	}
}

func claimsDoc() doc {
	return doc{
		name:     cmdClaims,
		args:     "[--json] [--report] [--local-compiler] [--download-compiler] [dir]",
		need:     "",
		summary:  "build and prove the project in dir, which can take minutes, and show what publish would claim",
		examples: []string{"rtly claims", "rtly claims --json ./my-package"},
		exits:    []int{0, 1, 2, 3, 5},
		notes: "Prints a summary, or with --json the whole claims file. " +
			"With --report it also writes .rtly/report from the same build, " +
			"also when a proof fails. " +
			"Runs the proofs: a Bazel package is built and tested. " +
			"A failed test is only a warning when every proof passed. " +
			"A folder without MODULE.bazel gets no proof claims. " +
			"Claims every rattle_library the package ships. Those under examples/ or tests/ count only " +
			"when there is no other, and a folder with its own MODULE.bazel never counts. " +
			"Several libraries need MODULE.bazel in the package folder. " +
			"Bazel runs without your bazelrc files, as on the hub. " +
			"Only the registry and Rust channel lines of .bazelrc are kept.",
		hub: false,
	}
}

func toolDocs() []doc { //nolint:funlen // one entry per command
	return []doc{
		{
			name:    cmdInit,
			args:    initArgsText,
			need:    "",
			summary: "write rattlery.json for the project in dir (default: here)",
			examples: []string{
				initExample,
				"rtly init --name github.com/acme/widgets --version 0.1.0",
			},
			exits: []int{0, 1, 2, 5},
			notes: "Works offline when a toolchain is installed. Without one it takes the newest " +
				"one on the hub. Anything not given as a flag is kept from an existing rattlery.json, " +
				"and the version follows MODULE.bazel. Without rattlery.json, a project with a maraca.toml, " +
				"a Rattle.json or only BUILD files is taken over: init writes the missing build files, never " +
				"changes the other tool's file and lists what is left. --yes writes into other folders " +
				"without asking. The rest is read from the project: the name from the origin remote, " +
				"such as github.com/acme/widgets or gitlab.com/group/widgets, " +
				"the version from MODULE.bazel, the licence from LICENSE, the toolchain from the Bazel workspace or antt, " +
				"the description from README.md. --keywords sets up to 5 topic words. " +
				"The deps are the direct rows of rtly.lock. " +
				"--ci also writes the publish workflow for GitHub or GitLab. " +
				"A new publish workflow comes with one that runs rtly test on pull requests and the default branch; " +
				"publishing does not wait for it. --test adds it to a project that already publishes from CI " +
				"and leaves its publish workflow as it is. " +
				"A workflow of another name that publishes the package gets no second one beside it. " +
				"A workflow rtly wrote and nobody edited is updated in place. " +
				"--update-ci also replaces pins you or a bot changed. Without it, an older rtly never replaces a newer one. " +
				"The source hash covers every file rtly would upload, rattlery.json excluded. " +
				"Rewrites an existing rattlery.json. Running --ci again on an up-to-date workflow exits 0. " +
				"--agents only writes AGENTS.md, takes no other flag but --json and never changes an existing one. " +
				"To take over a package that Rattlery imported, publish its next version: " + claimPage,
			hub: false,
		},
		publishDoc(),
		claimsDoc(),
		checkDoc(),
		lspDoc(),
		editorDoc(),
		{
			name:    cmdMCP,
			args:    "[install|remove] [<agent>...] [--all] [--dry-run] [--json]",
			need:    "",
			summary: "serve rtly to AI agents over MCP (stdio), or set them up",
			examples: []string{
				"rtly mcp install",
				"rtly mcp install --all",
				"rtly mcp remove --all",
				"rtly mcp",
			},
			exits: []int{0, 1, 2, 4},
			notes: "Serves these tools over MCP: search_packages, get_package, get_readme, get_contracts, " +
				"compare_versions, list_dependencies, audit_dependencies, verify_dependencies, " +
				"add_dependencies, remove_dependencies, update_dependencies, sync_dependencies, " +
				"write_manifest, prove_package, publish_package, create_project, get_login_status, " +
				"start_login, get_settings, find_definition, find_uses, read_contracts, check_promises and " +
				"read_goals. " +
				"publish_package is a dry run unless confirm holds the exact " +
				"name@version. start_login hands you an address and code that only you can confirm. " +
				"Any MCP client can run rtly mcp. " +
				"install registers it and copies the rtly skill into the AI coding agents on this machine, " +
				"asking once for each at a terminal. Without a terminal it only lists them, unless --all or " +
				"names are given. remove undoes it. The names are " + agentIDs() + ".",
			hub: false,
		},
		{
			name: cmdVersion, args: "", need: "",
			summary:  "print the rtly version",
			examples: []string{"rtly version"},
			exits:    []int{0},
			notes:    "",
			hub:      false,
		},
		{
			name: cmdHelp, args: "[command|topic]", need: "",
			summary:  "print this help, or the help of one command or topic",
			examples: []string{"rtly help add", "rtly help trust"},
			exits:    []int{0, 2},
			notes:    "",
			hub:      false,
		},
	}
}

func toolchainDoc() doc {
	return doc{
		name: cmdToolchain,
		args: "install [--json] [--bazelrc <file>] | std [off] | pin <version> [--json] | list | " +
			"remove <version> | compare [--offline] [--local-compiler] [--download-compiler]",
		need:    "a subcommand, such as install",
		summary: "install, pin, list, remove or compare the verified Rattle toolchain",
		examples: []string{
			installToolchain,
			"rtly toolchain install --json",
			"rtly toolchain install --bazelrc user.bazelrc",
			"rtly toolchain std",
			"rtly toolchain std off",
			"rtly toolchain pin 0.1.1",
			"rtly toolchain list",
			"rtly toolchain remove 0.1.0",
			"rtly toolchain compare",
		},
		exits: []int{0, 1, 2, 3, 4, 5, 7},
		notes: "Fetches the package github.com/rattlery/rattle-toolchain like any other package: " +
			"it checks the signed log, " +
			"the witnesses and the archive hash, unpacks it and links rattle and antt in ~/.rattle/bin. " +
			"min_tier covers dependencies, not the toolchain. " +
			"Prints the PATH line, or with --json one line of JSON. Nothing in the package runs during the install. " +
			"Where bazel needs a line for MODULE.bazel, it prints one with path = \".rtly/rattle\" and makes that " +
			"link in the project, which a later install moves to the new toolchain. A line rtly wrote with the " +
			"full path is changed to it, and a path you wrote yourself is left alone with a warning. " +
			"A version already installed is not downloaded again, and a changed one is repaired. " +
			"publish, claims and recheck do this themselves when no toolchain is there.\n\n" +
			"Before the first such download rtly asks a person at a terminal. Where nobody can be asked, it " +
			"downloads only when allowed: this command, --download-compiler, RTLY_DOWNLOAD_COMPILER=1, or " +
			"download_compiler = true in rtly.toml or rtly/config.toml.\n\n" +
			"--bazelrc <file> instead writes lines marked # rtly into that file, which make bazel use this " +
			"toolchain and one shared build cache. MODULE.bazel stays as it is, and the other lines of the file " +
			"do too. It prints the try-import line when .bazelrc does not read the file, and warns when git " +
			"does not ignore it. A file outside the project gets a warning, since Bazel projects without Rattle " +
			"that read it then fail.\n\n" +
			"std, in a Bazel project, downloads the standard library that Rattlery built and checked on its own builder " +
			"for the installed toolchain, checks it against the hash in the toolchain package and makes " +
			"this project's builds use it. Your own code is still proved here. A toolchain that names no " +
			"standard library has none to download: std says so and exits 0. Copies for older toolchains " +
			"are then removed. std off undoes it. In a project that used it, it also removes the standard library " +
			"for every project on this machine. In one that never did, the files stay: rtly cache clean removes them.\n\n" +
			"pin writes toolchain = \"<version>\" to rtly.toml, and install then takes only that version.\n\n" +
			"compare hashes your own rattle and antt, from RATTLE_HOME or PATH, and sets them beside those of " +
			"our newest installed toolchain. With none installed it asks before it downloads ours. " +
			"A yes there counts for that one download. A yes saved before or a setting above that allows downloads " +
			"counts too. It reads the hashes and installs nothing. " +
			"different means the bytes are not equal, which is not an error: " +
			"another Rattle commit, system or folder path can give other bytes.",
		hub: false,
	}
}

func keyDocs() []doc {
	return []doc{
		{
			name:    cmdKey,
			args:    "new | add <owner> | remove <owner> <key-id> | require <github.com/owner/name> | off <owner>",
			need:    "a subcommand, such as new",
			summary: "make an owner key and require it for a package",
			examples: []string{
				"rtly key new",
				"rtly key add github.com/acme",
				"rtly key require github.com/acme/widgets",
			},
			exits: []int{0, 1, 2, 4},
			notes: "An owner is a name without its last part, such as github.com/acme or gitlab.com/group. " +
				"The key file is " + "owner.key in your config folder, or the path in RTLY_KEY. " +
				"key remove revokes the key: versions it already signed stay valid. " +
				"rtly publish signs with it, which counts once the key is added with rtly key add. " +
				"Once registered, every release of the owner needs the signature, so publishing from CI without the key stops: " +
				"add asks first, and --yes answers for scripts. The key helps only when it stays off GitHub, " +
				"and everyone else should publish from CI with the GitHub login. " +
				"key off ends the requirement and removes every registered key, so add them again to turn it back on. " +
				"While it is on, add, remove and off are signed by a registered key: " +
				"remove and off use your key file, add needs --sign-with <registered key file>. " +
				"Removing the last key also ends the requirement. " +
				"key require makes one named package need the signature. " +
				"The first key of an owner asks you to sign in to GitHub again, so CI cannot add it. " +
				"Keep a second key somewhere safe: point RTLY_KEY at another file, run rtly key new, " +
				"then rtly key add with --sign-with <first key file>. " +
				"Lost the key? Write to security@rattlery.dev.",
			hub: true,
		},
	}
}

func logoutDoc() doc {
	return doc{
		name: cmdLogout, args: argsJSON, need: "",
		summary:  "revoke this device's remembered login and forget it",
		examples: []string{"rtly logout"},
		exits:    []int{0, 1, 2, 4},
		notes:    "",
		hub:      true,
	}
}

func doctorDoc() doc {
	return doc{
		name:     cmdDoctor,
		args:     "[--publish] [--json]",
		need:     "",
		summary:  "check this machine and the hub",
		examples: []string{"rtly doctor", "rtly doctor --publish"},
		exits:    []int{0, 4, 5},
		notes: "Publishing needs x86-64 Linux, and bazel on PATH for a Bazel project. " +
			"Where that is missing doctor says so as a note " +
			"and exits 0, or 5 with --publish. On x86-64 Linux it also names what the project in this folder needs: " +
			"bazel, gcc and AVX2 for a Bazel project.\n\n" + jsonNote(),
		hub: true,
	}
}

func noticeDocs() []doc {
	return []doc{
		{
			name:    cmdDeprecate,
			args:    "<github.com/owner/name> <message> [--successor github.com/owner/name]",
			need:    "a package and a message, such as github.com/acme/widgets \"use github.com/acme/gadgets\"",
			summary: "mark a whole package as deprecated",
			examples: []string{
				"rtly deprecate github.com/acme/widgets \"moved\" --successor github.com/acme/gadgets",
			},
			exits: []int{0, 1, 2, 4},
			notes: "The message and the successor are logged and shown on the package page. " +
				"rtly add and rtly update warn about it.",
			hub: true,
		},
		{
			name:     cmdUndeprecate,
			args:     argsOwnerName,
			need:     needPackage,
			summary:  "remove a package's deprecation",
			examples: []string{"rtly undeprecate github.com/acme/widgets"},
			exits:    []int{0, 1, 2, 4},
			notes:    "",
			hub:      true,
		},
		{
			name:    cmdAudit,
			args:    "[github.com/owner/name] [--fix] [--calls] [--fail-on-weaker] [--json]",
			need:    "",
			summary: "check rtly.lock against yanks, deprecations and advisories",
			examples: []string{
				"rtly audit", "rtly audit --fix", "rtly audit --calls --fail-on-weaker",
			},
			exits: []int{0, 1, 2, 4, 8},
			notes: "--fix moves a yanked or advised version to the newest one without the problem, " +
				"staying inside the range in rtly.toml. rtly.lock keeps that version when a package asks for a lower one.\n\n" +
				"Lists every locked version that is yanked, whose package is deprecated, " +
				"or that an advisory names. Without --fix it changes nothing. It exits 1 when a problem is left. " +
				"It also notes each locked package with a contract that promises nothing, which does not change the exit.\n\n" +
				"With allowed_licenses = [\"Apache-2.0\", \"MIT\"] in rtly.toml, it also warns about each locked package " +
				"whose licence that list does not cover, or whose licence is not known. This does not change the exit.\n\n" +
				"A name checks, and with --fix moves, that package only.\n\n" +
				"--calls also lists the functions of the locked packages that your code calls, those without a " +
				"proved contract first. It changes the exit code only with the gate below. " +
				"It reads the sources without building them " +
				"and leaves out tests and generated code. Calls into std, core and alloc are skipped, also when the " +
				"toolchain package is locked. It names the uses it could not resolve, and counts method calls, " +
				"which it does not list. In the contract column, none means the function has no contract, not proved " +
				"means it has one that the package does not claim as proved, not checked yet that no proof run " +
				"has listed the claims of that version, proved by re-check means the checker's signed re-check proves it, " +
				"and not known means a claim could not " +
				"be read or matched to this function. A crate-wide claim, such as memory safety, is no function's contract." +
				"\n\n" + gateNote + " audit --calls then exits 8 on a call without a proved contract, " +
				"and on a locked package that is not installed. Unresolved names and method calls are not judged. " +
				"Problems the audit finds still exit 1." + "\n\n" + jsonNote(),
			hub: true,
		},
	}
}

func hubDocs() []doc {
	return []doc{
		logoutDoc(),
		doctorDoc(),
		{
			name: cmdLogin, args: "[--remember]", need: "",
			summary:  "log in to the hub with your GitHub account, once or for good on this device",
			examples: []string{"rtly login", "rtly login --remember"},
			exits:    []int{0, 1, 2, 4},
			notes:    "",
			hub:      true,
		},
		{
			name:     cmdLink,
			args:     "gitlab <namespace> [scope]",
			need:     "gitlab and a namespace path, such as acme or acme/libs",
			summary:  "let a GitLab namespace publish to your GitHub scope from CI",
			examples: []string{"rtly link gitlab acme"},
			exits:    []int{0, 1, 2, 4},
			notes:    "Logs you in with GitHub, then links the namespace to your login, or to the scope you name.",
			hub:      true,
		},
		{
			name:     cmdUnlink,
			args:     "gitlab <namespace> [scope]",
			need:     "gitlab and a namespace path, such as acme or acme/libs",
			summary:  "remove a GitLab namespace link",
			examples: []string{"rtly unlink gitlab acme"},
			exits:    []int{0, 1, 2, 4},
			notes:    "",
			hub:      true,
		},
		{
			name:    cmdYank,
			args:    "<github.com/owner/name@version> [--reason TEXT]",
			need:    "a package and version, such as github.com/acme/widgets@1.2.0",
			summary: "warn when a version is installed, and skip it when none is named",
			examples: []string{
				"rtly yank github.com/acme/widgets@1.2.0 --reason \"leaks the token\"",
			},
			exits: []int{0, 1, 2, 4},
			notes: "The reason is plain text of up to 500 characters. It is logged and shown next to the yank.",
			hub:   true,
		},
		{
			name:     cmdUnyank,
			args:     "<github.com/owner/name@version>",
			need:     "a package and version, such as github.com/acme/widgets@1.2.0",
			summary:  "undo a yank",
			examples: []string{"rtly unyank github.com/acme/widgets@1.2.0"},
			exits:    []int{0, 1, 2, 4},
			notes:    "",
			hub:      true,
		},
	}
}

const (
	initArgsText = "[--ci] [--update-ci] [--test] [--name github.com/owner/name] [--version V] " +
		"[--description T] [--keywords a,b] " +
		"[--license L] [--toolchain H] [--yes] [--agents] [--download-compiler] [--json] [dir]"
	initExample = "rtly init --ci"
)

func docFor(name string) (*doc, bool) {
	all := docs()

	for i := range all {
		if all[i].name == name {
			return &all[i], true
		}
	}

	return nil, false
}

func (entry *doc) usageLine() string {
	return strings.TrimSpace("rtly " + entry.name + " " + entry.args)
}

type helpGroup struct {
	title string
	cmds  []string
}

func helpGroups() []helpGroup {
	return []helpGroup{
		{
			"Getting packages",
			[]string{
				cmdSearch,
				cmdInfo,
				cmdDocs,
				cmdAdd,
				cmdRemove,
				cmdInstall,
				cmdRun,
				cmdBuild,
				cmdTest,
				cmdUninstall,
				cmdUpdate,
				cmdOutdated,
				cmdFetch,
				cmdLock,
				cmdVendor,
				cmdDiff,
			},
		},
		{
			"Dependencies",
			[]string{
				cmdList,
				cmdTree,
				cmdWhy,
				cmdTidy,
				cmdOverride,
				cmdLicenses,
				cmdSBOM,
				cmdCache,
			},
		},
		{"Checking", []string{cmdVerify, cmdAudit, cmdRecheck, cmdDoctor}},
		{
			"Publishing",
			[]string{
				cmdNew,
				cmdInit,
				cmdBump,
				cmdClaims,
				cmdCheck,
				cmdPack,
				cmdPublish,
				cmdSign,
				cmdLink,
				cmdUnlink,
				cmdYank,
				cmdUnyank,
				cmdDeprecate,
				cmdUndeprecate,
				cmdKey,
			},
		},
		{"Account", []string{cmdLogin, cmdWhoami, cmdLogout}},
		{"Editors", []string{cmdLSP, cmdEditor}},
		{"Other", []string{cmdToolchain, cmdSelf, cmdCompletion, cmdMCP, cmdVersion, cmdHelp}},
	}
}

func networkNote(name string) string {
	switch name {
	case cmdPack,
		cmdSign,
		cmdVersion,
		cmdHelp,
		cmdRemove,
		cmdTidy,
		cmdUninstall,
		cmdTree,
		cmdList,
		cmdCache,
		cmdLicenses,
		cmdSBOM,
		cmdWhy,
		cmdOverride,
		cmdWhoami,
		cmdNew,
		cmdCompletion,
		cmdEditor:
		return "not needed."
	case cmdLSP:
		return "needed to search, add and update packages and to read what the hub says about them. " +
			"It asks https://api.rattlery.dev unless RTLY_HUB is set."
	case cmdClaims, cmdTest, cmdCheck:
		return "not needed with a toolchain installed. Without one it fetches it from the hub, where that is allowed."
	case cmdInit:
		return "not needed with a toolchain installed. Without one it asks the hub for the newest, " +
			"and a local build of rtly asks GitHub for the newest release with --ci."
	case cmdBump:
		return "not needed. With it, the new claims are compared with the published version."
	case cmdSelf:
		return "needed. It downloads from the rtly releases on GitHub, or from RTLY_RELEASES."
	case cmdToolchain:
		return "needed. It talks to the hub, https://api.rattlery.dev unless RTLY_HUB is set."
	}

	return "needed. It talks to the hub, https://api.rattlery.dev unless RTLY_HUB is set."
}

func readFilesNote(name string) (string, bool) {
	switch name {
	case cmdSearch:
		return "writes nothing in this folder. The answer, for --offline, and what it saw of the log " +
			"go in your user folders.", true
	case cmdVerify:
		return "writes what it saw of the log to .rtly in the project folder and your user folders.", true
	case cmdKey:
		return "key new writes owner.key in your config folder.", true
	case cmdLSP:
		return "writes what the commands the editor runs write, such as a check on save or adding a package.", true
	case cmdEditor:
		return "setup writes your editor's settings files, and nothing with --dry-run. trust and " +
			"untrust write the list in your config folder.", true
	}

	return "", false
}

func filesNote(name string) string {
	if note, ok := readFilesNote(name); ok {
		return note
	}

	switch name {
	case cmdAdd, cmdUpdate:
		return "writes rtly.lock, rtly.toml and .rtly/pkgs in the project folder, " +
			"and in a Bazel project MODULE.bazel, .bazelrc and .bazelignore." + projectNote
	case cmdRemove, cmdTidy:
		return onlyWithFix(name) +
			"changes rtly.lock, rtly.toml and .rtly/pkgs in the project folder, " +
			"and in a Bazel project MODULE.bazel, .bazelrc and .bazelignore." + projectNote
	case cmdCache:
		return "clean removes the cached downloads, the programs rtly run built, the Bazel cache " +
			"and the ready-made standard library in your user folders. " +
			"dir and info write nothing."
	case cmdLock:
		return "writes rtly.lock and .rtly/pkgs in the project folder, and in a Bazel project MODULE.bazel, " +
			".bazelrc and .bazelignore. With --check it writes nothing." + projectNote
	case cmdFetch, cmdVendor:
		return "writes .rtly/pkgs or vendor/rtly in the project folder, and the archive cache in your user cache folder. " +
			"In a Bazel project it adds a line to .bazelignore and the shared cache line to .bazelrc." +
			projectNote
	case cmdInit:
		return "writes rattlery.json in the project folder, and with --ci the publish and test workflows."
	case cmdLogin, cmdLogout:
		return loginFilesNote(name)
	case cmdToolchain:
		return "writes ~/.rattle/toolchains, ~/.rattle/workspaces and ~/.rattle/bin, " +
			"and pin writes rtly.toml in the current folder. " +
			"std writes ~/.cache/rtly/std, .rtly/std.bazelrc and one line of .bazelrc. " +
			"In a project that builds with Bazel, install makes the link .rtly/rattle, adds .rtly to .bazelignore " +
			"and may change the path in MODULE.bazel. In a project it also adds the shared cache line to .bazelrc, " +
			"except in CI. With --bazelrc it writes that file and leaves all three alone. " +
			"Inside a project install uses its rtly.toml and saved checkpoint, " +
			"and outside one it keeps its checkpoint in ~/.rattle."
	}

	return toolFilesNote(name)
}

func loginFilesNote(name string) string {
	if name == cmdLogin {
		return "with --remember, saves the login in the system keychain."
	}

	return "removes the saved login from the system keychain."
}

func installFilesNote(name string) string {
	switch name {
	case cmdInstall:
		return "writes the program to your bin folder, installed.json in your config folder, " +
			"a work folder in your user cache folder and the toolchain in ~/.rattle."
	case cmdBump:
		return "writes rattlery.json and MODULE.bazel in this folder, where they hold a version."
	case cmdRun:
		return "for a package, writes the built program and a work folder in your user cache folder, and the " +
			"toolchain in ~/.rattle. Nothing in your project or on your PATH. " +
			"In your own project it writes what rtly build writes, the line in .bazelrc for the " +
			"shared cache " + bazel.CacheShown + " included."
	case cmdBuild:
		return "writes Bazel's bazel-* links and the link .rtly/rattle in the project, .rtly/pkgs where " +
			"a locked package is missing, and the toolchain in ~/.rattle. It adds the line " +
			"try-import %workspace%/.rtly/bazelrc to .bazelrc, so that Bazel keeps what it builds in " +
			bazel.CacheShown + ", shared by your projects, unless you set a cache of your own."
	case cmdTest, cmdCheck:
		return "writes Bazel's own files, such as its bazel-* links, the folder .rtly in the project " +
			"and the toolchain in ~/.rattle. .bazelignore may gain .rtly, and rtly test adds the " +
			"line of the shared cache to .bazelrc as build does."
	case cmdOverride:
		return "writes .rtly, and in a Bazel project .bazelrc and .bazelignore." + projectNote
	case cmdUninstall:
		return "removes those programs, their entry in installed.json and their work folder."
	case cmdMCP:
		return "install and remove write the MCP config of each agent they name, " +
			"~/.agents/skills/rtly and an agent's own skill folder. " +
			"A tool that changes a project writes what its command writes: add, remove, " +
			"update, fetch, lock " +
			"and verify write rtly.toml, rtly.lock, .rtly and in a Bazel project MODULE.bazel, .bazelrc " +
			"and .bazelignore, " +
			"init writes rattlery.json and with ci the publish workflow. add takes dry_run."
	default:
		return "writes none."
	}
}

func toolFilesNote(name string) string {
	switch name {
	case cmdClaims:
		return "writes the Rattle toolchain in ~/.rattle when none is installed, and with --report " +
			".rtly/report in your project."
	case cmdInfo, cmdDocs:
		return "writes nothing in this folder, .rtly included. What it saw of the log, and an archive " +
			"it had to download, go in your user folders."
	case cmdPack:
		return "writes archive.tar.gz and claims.json in the --out folder."
	case cmdRecheck:
		return "writes .rtly in the current folder, the archive and Bazel caches in your user cache folder, " +
			"such as ~/.cache/rtly, and what it trusts of the log in your user config folder."
	case cmdNew:
		return "creates a folder named after the project or package in the current folder."
	case cmdSelf:
		return "update replaces the rtly program itself. install and uninstall write or remove that program, " +
			"your user PATH entry and the Windows app entry. On Linux and macOS uninstall removes the program, " +
			"~/.rattle and the download cache after asking."
	case cmdSign:
		return "writes the signature file named by -o."
	case cmdAudit:
		return "writes none. With --fix it writes rtly.lock and .rtly/pkgs in the project folder, " +
			"and in a Bazel project MODULE.bazel." + projectNote
	default:
		return installFilesNote(name)
	}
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
	if name == "claim" {
		return "there is no claim command: you take over an imported package by publishing its " +
			"next version.\nSee " + claimPage
	}

	hints := map[string]string{
		"ls":        "rtly list shows the packages in rtly.lock",
		"licences":  "rtly licenses lists them",
		"i":         "rtly add adds a package, rtly fetch installs what rtly.lock lists",
		"show":      "rtly info shows a package",
		"readme":    "rtly docs <package> --readme prints it",
		"contracts": "rtly docs <package> shows them",
		"freeze":    "rtly list shows the packages in rtly.lock",
		"-v":        "rtly version prints the version",
		"rm":        "rtly remove takes a package out",
		"upgrade":   "rtly update moves packages to newer versions",
		"sync":      "rtly fetch installs what rtly.lock lists",
	}
	if hint, ok := hints[name]; ok {
		return fmt.Sprintf("unknown command %q: %s. Run rtly --help.", name, hint)
	}

	best, bestDist := "", maxDistance+1

	for word, hint := range hints {
		if len(word) >= minTypoWord && distance(name, word) == 1 {
			return fmt.Sprintf("unknown command %q: %s. Run rtly --help.", name, hint)
		}
	}

	all := docs()

	for i := range all {
		dist := distance(name, all[i].name)
		if dist < bestDist {
			best, bestDist = all[i].name, dist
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
	if len(args) == 1 && (args[0] == flagVersion || args[0] == "-V") {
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

	if hasHelpFlag(ownArgs(args[1:])) {
		printCommandHelp(stdout, entry)

		return exitOK, true
	}

	return 0, false
}

func needsHub(name string) bool {
	entry, known := docFor(name)

	return known && entry.hub
}

const bazelCacheNote = "A try-import line in .bazelrc lets your projects share one Bazel cache " +
	"of builds and proofs, " + bazel.CacheShown + ", which rtly keeps at about 20 GB. " +
	"A disk_cache or remote_cache of your own wins. --locked and --frozen leave .bazelrc as it is."

const fetchNote = "Reads rtly.lock. Archives are kept in a shared cache, " +
	"so a package is downloaded once per machine. " +
	"--offline installs only from that cache and vendor/rtly, and says which rows no saved checkpoint covers. " +
	"It warns when rtly.lock does not match rtly.toml."

func vendorDoc() doc {
	return doc{
		name:     cmdVendor,
		args:     argsOffline,
		need:     "",
		summary:  "copy the archives in rtly.lock into vendor/rtly",
		examples: []string{"rtly vendor", "rtly vendor --offline"},
		exits:    []int{0, 1, 2, 3, 4},
		notes: "Every archive is checked against its sha256 in rtly.lock. " +
			"The hub's signed log checkpoint is saved beside them. " +
			"rtly fetch uses vendor/rtly when the cache and the hub have nothing.",
		hub: true,
	}
}

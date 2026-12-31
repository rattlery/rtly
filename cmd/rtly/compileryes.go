package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	flagDownloadCompiler = "--download-compiler"
	compareURL           = "https://rattlery.dev/toolchain"
	ownBuildURL          = "https://rattlery.dev/toolchain#build-it-yourself"
	ownBuildTime         = "hours: 4 to 6 on 12 cores with 32 GiB of RAM"
)

// mcpKey marks a run that an MCP tool asked for.
type mcpKey struct{}

// noCompilerError is ErrNoToolchain where nobody has allowed the download.
type noCompilerError struct{ agent bool }

func (e noCompilerError) Error() string {
	if e.agent {
		return "no Rattle compiler was found. Ask your user which they want, then do it:\n" +
			"1. (recommended) Rattlery's prebuilt compiler: " + installToolchain +
			". Ready in minutes, and " + compareURL + " shows how to compare it with other people's builds.\n" +
			"2. Their own build from Anthropic's source, which takes " + ownBuildTime + ": " +
			ownBuildURL + ", then set RATTLE_HOME to it.\n" +
			"If they have already said yes to the download, just run " + installToolchain + "."
	}

	return "no Rattle compiler was found. Run " + installToolchain + " to get Rattlery's build" +
		", or set RATTLE_HOME to your own build.\n" +
		"On throwaway machines such as CI, set " + agent.DownloadCompilerEnv + "=1 instead."
}

func (noCompilerError) Unwrap() error { return claims.ErrNoToolchain }

func askingAgent(ctx context.Context) bool {
	return !underCI(os.Getenv) && (agent.AI(os.Getenv) || ctx.Value(mcpKey{}) != nil)
}

func noCompiler(ctx context.Context) error { return noCompilerError{agent: askingAgent(ctx)} }

// allowedHere tells that this run or this machine has a yes to the download.
func allowedHere() bool { return agent.DownloadCompiler() || saidYesBefore() || installedBefore() }

// installedBefore holds where a toolchain of ours is installed, by this rtly or an older one.
func installedBefore() bool {
	root, err := toolchain.DefaultRoot()

	return err == nil && len(toolchain.List(root)) > 0
}

// projectAllows looks for the line or a pinned release from dir up to the top of its project.
func projectAllows(dir string) bool {
	for {
		cfg, err := config.Load(dir)
		if err == nil && (cfg.DownloadCompiler || cfg.Toolchain != "") {
			return true
		}

		_, gitErr := os.Lstat(filepath.Join(dir, ".git"))
		if gitErr == nil || bazel.IsProject(dir) || dir == filepath.Dir(dir) {
			return false
		}

		dir = filepath.Dir(dir)
	}
}

func compilerHere(root string) bool {
	return toolchainOnPath(root) || claims.OwnRattle() != "" ||
		workspaceFor(root, pinnedHere(root)) != ""
}

// compilerWanted gives the root where this machine can run our compiler and finds none.
func compilerWanted(ctx context.Context, deps env) (string, bool) {
	root, err := toolchain.DefaultRoot()
	host := thisMachine(ctx)

	return root, err == nil && deps.canPublish && !agent.LocalCompiler() &&
		toolchain.CheckPlatform(host.goos, host.goarch, host.cpuinfo) == nil && !compilerHere(root)
}

// setUpCompiler gets the compiler at setup where there is a yes, and writes nothing into the project.
func setUpCompiler(ctx context.Context, deps env, dir string) error {
	root, wanted := compilerWanted(ctx, deps)
	abs, absErr := filepath.Abs(dir)
	found := absErr == nil

	if !wanted || !found {
		return nil
	}

	target := bazel.ProjectDir(abs)

	if !allowedHere() && !projectAllows(target) {
		yes, err := yesAtSetup(ctx, deps, root)
		if !yes {
			return err
		}
	}

	opts, err := install(ctx, deps, target, claimsPatience, func(line string) {
		say.Printf(deps.stdout, "%s\n", line)
	})

	return afterInstall(deps, root, opts.Root, err)
}

// yesAtSetup asks a person, and tells a script or an agent how to say yes.
func yesAtSetup(ctx context.Context, deps env, root string) (bool, error) {
	switch {
	case askingAgent(ctx):
		say.Printf(deps.stdout, "%s\n", sentence(noCompiler(ctx).Error()))
	case !personThere(ctx, deps):
		say.Printf(deps.stdout, "Get the compiler with: %s\n", installToolchain)
	default:
		return askAtSetup(ctx, deps, root)
	}

	return false, nil
}

func sentence(text string) string { return strings.ToUpper(text[:1]) + text[1:] }

func askAtSetup(ctx context.Context, deps env, root string) (bool, error) {
	out := deps.errlog.Writer()

	say.Printf(out, "Get the compiler now? Rattlery's Rattle toolchain, into %s [Y/n] ", root)

	said := readAnswer(ctx, deps.stdin)

	stopped := ctx.Err()
	if stopped != nil {
		say.Printf(out, "\n")

		return false, stopped //nolint:wrapcheck // Ctrl-C, which the caller knows
	}

	if said.late || !enterOrYes(said) {
		say.Printf(deps.stdout, "Not now: rtly asks again when it needs the compiler. Or run %s.\n",
			installToolchain)

		return false, nil
	}

	rememberYes()

	return true, nil
}

// enterOrYes reads an answer whose default is yes. Input that ends without a word is no answer.
func enterOrYes(said typed) bool {
	answer := strings.ToLower(strings.TrimSpace(said.line))

	return said.err == nil && answer == "" || answer == "y" || answer == wordYes
}

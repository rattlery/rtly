package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/progress"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	flagDownloadCompiler = "--download-compiler"
	compareURL           = "https://rattlery.dev/toolchain"
	ownBuildURL          = "https://rattlery.dev/toolchain#build-it-yourself"
	ownBuildTime         = "hours: 4 to 6 on 12 cores with 32 GiB of RAM"
	setupLookup          = 5 * time.Second
)

// mcpKey marks a run that an MCP tool asked for.
type mcpKey struct{}

// noCompilerError is ErrNoToolchain where nobody has allowed the download.
type noCompilerError struct {
	size  int64
	agent bool
}

func (e noCompilerError) Error() string {
	if e.agent {
		return "no Rattle compiler was found. Ask your user which they want, then do it:\n" +
			"1. (recommended) Rattlery's prebuilt compiler: " + installToolchain + e.unpacked() +
			". Ready in minutes, and " + compareURL + " shows how to compare it with other people's builds.\n" +
			"2. Their own build from Anthropic's source, which takes " + ownBuildTime + ": " +
			ownBuildURL + ", then set RATTLE_HOME to it.\n" +
			"If they have already said yes to the download, just run " + installToolchain + "."
	}

	return "no Rattle compiler was found. Run " + installToolchain + " to get Rattlery's build" +
		e.unpacked() + ", or set RATTLE_HOME to your own build.\n" +
		"On throwaway machines such as CI, set " + agent.DownloadCompilerEnv + "=1 instead."
}

func (noCompilerError) Unwrap() error { return claims.ErrNoToolchain }

func (e noCompilerError) unpacked() string {
	if e.size <= 0 {
		return ""
	}

	return " (" + progress.Size(e.size) + " unpacked)"
}

// fields are the facts of the message for a JSON reply.
func (e noCompilerError) fields() map[string]any {
	return map[string]any{
		"ask_user": e.agent, "recommended": "prebuilt",
		"prebuilt": map[string]any{
			"command": installToolchain, "unpacked_bytes": e.size, "compare": compareURL,
		},
		"own_build": map[string]any{"guide": ownBuildURL, "takes": ownBuildTime},
	}
}

func askingAgent(ctx context.Context) bool {
	return !underCI(os.Getenv) && (agent.AI(os.Getenv) || ctx.Value(mcpKey{}) != nil)
}

func noCompiler(ctx context.Context, size int64) error {
	return noCompilerError{size: size, agent: askingAgent(ctx)}
}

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

// compilerWanted holds where this machine can run our compiler and finds none.
func compilerWanted(ctx context.Context, deps env) bool {
	root, err := toolchain.DefaultRoot()
	host := thisMachine(ctx)

	return err == nil && deps.canPublish && !agent.LocalCompiler() &&
		toolchain.CheckPlatform(host.goos, host.goarch, host.cpuinfo) == nil && !compilerHere(root)
}

// setUpCompiler offers the compiler where setup finds none, and writes nothing into the project.
func setUpCompiler(ctx context.Context, deps env, dir string) error {
	abs, absErr := filepath.Abs(dir)
	found := absErr == nil

	if !found || !compilerWanted(ctx, deps) {
		return nil
	}

	target := bazel.ProjectDir(abs)

	if !askingAgent(ctx) || allowedHere() || projectAllows(target) {
		return offerCompiler(ctx, deps, target)
	}

	refusal, err := sizedRefusal(ctx, deps, target)
	if err != nil {
		return err
	}

	say.Printf(deps.stdout, "%s\n", sentence(refusal.Error()))

	return nil
}

func sentence(text string) string { return strings.ToUpper(text[:1]) + text[1:] }

var errLater = errors.New("the compiler is left for later")

// setupInstall runs one install whose download waits for offer.
func setupInstall(
	ctx context.Context, deps env, dir string, patience time.Duration,
	offer func(opts *toolchain.Options, size int64) error,
) (toolchain.Options, error) {
	opts, err := toolchainOptions(ctx, deps, dir)
	if err != nil {
		return opts, err
	}

	opts.Hub.GiveUp = time.Now().Add(patience)
	opts.Hub.Downloading = func(size int64) error {
		bad := unsettled(ctx)
		if bad != nil {
			return bad
		}

		refused := offer(&opts, size)
		opts.Hub.GiveUp = time.Time{}

		return refused
	}

	err = toolchain.Install(ctx, &opts)

	return opts, err //nolint:wrapcheck // worded by toolchain
}

// sizedRefusal asks the hub for the size and downloads nothing.
func sizedRefusal(ctx context.Context, deps env, dir string) (noCompilerError, error) {
	got := noCompilerError{size: 0, agent: askingAgent(ctx)}

	_, err := setupInstall(ctx, deps, dir, setupLookup,
		func(_ *toolchain.Options, size int64) error {
			got.size = size

			return errLater
		})
	if errors.Is(err, context.Canceled) {
		return got, context.Canceled
	}

	return got, nil
}

// offerCompiler asks a person at setup and installs on a yes. A script gets the command.
func offerCompiler(ctx context.Context, deps env, dir string) error {
	if !personThere(ctx, deps) {
		refusal, err := sizedRefusal(ctx, deps, dir)
		if err != nil {
			return err
		}

		say.Printf(
			deps.stdout,
			"Get the compiler with: %s%s\n",
			installToolchain,
			refusal.unpacked(),
		)

		return nil
	}

	opts, err := setupInstall(ctx, deps, dir, claimsPatience,
		func(opts *toolchain.Options, size int64) error {
			return askAtSetup(ctx, deps, opts.Root, size)
		})
	if errors.Is(err, errLater) {
		say.Printf(deps.stdout, "Not now: rtly asks again when it needs the compiler. Or run %s.\n",
			installToolchain)

		return nil
	}

	return afterInstall(deps, opts.Root, opts.Root, err)
}

func askAtSetup(ctx context.Context, deps env, root string, size int64) error {
	out := deps.errlog.Writer()

	say.Printf(
		out,
		"Get the compiler now? Rattlery's Rattle toolchain, %s unpacked, into %s [Y/n] ",
		progress.Size(size),
		root,
	)

	said := readAnswer(ctx, deps.stdin)

	stopped := ctx.Err()
	if stopped != nil {
		say.Printf(out, "\n")

		return stopped //nolint:wrapcheck // Ctrl-C, which the caller knows
	}

	if said.late || !enterOrYes(said) {
		return errLater
	}

	rememberYes()
	say.Printf(deps.stdout, "Downloading the Rattle toolchain (%s unpacked) into %s, once.\n",
		progress.Size(size), root)

	return nil
}

// enterOrYes reads an answer whose default is yes. Input that ends without a word is no answer.
func enterOrYes(said typed) bool {
	answer := strings.ToLower(strings.TrimSpace(said.line))

	return said.err == nil && answer == "" || answer == "y" || answer == wordYes
}

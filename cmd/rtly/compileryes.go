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
	"github.com/rattlery/rtly/internal/initman"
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

	file := "rtly/config.toml"

	dir, err := os.UserConfigDir()
	if err == nil {
		file = filepath.Join(dir, noticeDir, "config.toml")
	}

	return "no Rattle compiler was found. Run " + installToolchain + " to get Rattlery's build" +
		e.unpacked() + ", or set RATTLE_HOME to your own build.\n" +
		"To allow downloads for good, put download_compiler = true in the project's " +
		config.FileName + " or in " + file + "."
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
func allowedHere() bool { return agent.DownloadCompiler() || saidYesBefore() }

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

type setupProject struct {
	root, dir string
	cfg       config.Config
}

// projectToSetUp finds the project of dir, where our compiler is wanted at all.
func projectToSetUp(deps env, dir string) (setupProject, bool) {
	none := setupProject{} //nolint:exhaustruct_v5 // nothing to set up

	root, err := toolchain.DefaultRoot()
	if err != nil || agent.LocalCompiler() {
		return none, false
	}

	abs, err := filepath.Abs(dir)
	if err != nil {
		return none, false
	}

	target := bazel.ProjectDir(abs)

	cfg, err := config.Load(target)
	if err != nil {
		warn(deps, []string{err.Error()})

		return none, false
	}

	return setupProject{root: root, dir: target, cfg: cfg}, true
}

func allowsAlready(cfg *config.Config) bool { return cfg.DownloadCompiler || cfg.Toolchain != "" }

// waitsForUser holds for an agent whose user has not chosen, so nothing that allows the download
// is written.
func waitsForUser(ctx context.Context, here bool) bool {
	return askingAgent(ctx) && !allowedHere() && (!here || claims.OwnRattle() != "")
}

func nothingToChoose(capable, here bool, cfg *config.Config) bool {
	return !capable || here || allowsAlready(cfg)
}

// setUpCompiler settles at setup whether the project in dir allows the download, and offers it.
// It tells whether it wrote into the project, which changes what rattlery.json hashes.
func setUpCompiler(ctx context.Context, deps env, dir string) (bool, error) {
	project, found := projectToSetUp(deps, dir)
	if !found {
		return false, nil
	}

	host := thisMachine(ctx)
	capable := deps.canPublish &&
		toolchain.CheckPlatform(host.goos, host.goarch, host.cpuinfo) == nil
	here := compilerHere(project.root)

	if waitsForUser(ctx, here) {
		if nothingToChoose(capable, here, &project.cfg) {
			return false, nil
		}

		return leaveChoice(ctx, deps, dir, &project)
	}

	if capable && !here {
		later, err := offerCompiler(ctx, deps, project.dir)
		if err != nil || later {
			return false, err
		}
	}

	return allowProject(deps, project.dir, &project.cfg), nil
}

// settleCompiler also restates rattlery.json where opts wrote one before the project changed.
func settleCompiler(ctx context.Context, deps env, dir string, opts *initman.Options) error {
	wrote, err := setUpCompiler(ctx, deps, dir)
	if err == nil && wrote && opts != nil {
		_, err = initman.Write(ctx, dir, opts)
	}

	return err //nolint:wrapcheck // worded by initman
}

func allowProject(deps env, dir string, cfg *config.Config) bool {
	if allowsAlready(cfg) {
		return false
	}

	err := config.SetDownloadCompiler(dir, true)
	if err != nil {
		warn(deps, []string{err.Error()})

		return false
	}

	say.Printf(deps.stdout, "Wrote download_compiler = true to %s, so rtly may download "+
		"Rattlery's compiler for this project.\n", filepath.Join(dir, config.FileName))

	return true
}

// leaveChoice keeps the choice open, and records that setup left it to `rtly toolchain install`.
func leaveChoice(ctx context.Context, deps env, typed string, project *setupProject) (bool, error) {
	wrote, dir := false, project.dir

	if !project.cfg.DownloadNamed {
		err := config.SetDownloadCompiler(dir, false)
		if err != nil {
			warn(deps, []string{err.Error()})
		}

		wrote = err == nil
	}

	refusal, err := sizedRefusal(ctx, deps, dir)
	if err != nil {
		return wrote, err
	}

	say.Printf(deps.stdout, "%s\n", sentence(refusal.Error()))

	if typed != "." {
		say.Printf(deps.stdout, "Run %s in %s, which also allows the download for this project.\n",
			installToolchain, typed)
	}

	return wrote, nil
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

// offerCompiler asks a person at setup and installs on a yes. It tells whether the answer was later.
func offerCompiler(ctx context.Context, deps env, dir string) (bool, error) {
	if !personThere(ctx, deps) {
		refusal, err := sizedRefusal(ctx, deps, dir)
		if err != nil {
			return false, err
		}

		say.Printf(
			deps.stdout,
			"Get the compiler with: %s%s\n",
			installToolchain,
			refusal.unpacked(),
		)

		return false, nil
	}

	opts, err := setupInstall(ctx, deps, dir, claimsPatience,
		func(opts *toolchain.Options, size int64) error {
			return askAtSetup(ctx, deps, opts.Root, size)
		})
	if errors.Is(err, errLater) {
		say.Printf(deps.stdout, "Not now: rtly asks again when it needs the compiler. Or run %s.\n",
			installToolchain)

		return true, nil
	}

	return false, afterInstall(deps, opts.Root, opts.Root, err)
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

// allowChosen writes the yes into a project whose setup left the choice open.
func allowChosen(deps env, dir string) {
	cfg, err := config.Load(dir)
	if err != nil || !cfg.DownloadNamed || cfg.DownloadCompiler || underCI(os.Getenv) ||
		agent.LocalCompiler() {
		return
	}

	err = config.SetDownloadCompiler(dir, true)
	if err != nil {
		warn(deps, []string{err.Error()})

		return
	}

	deps.errlog.Printf("Set download_compiler = true in %s, so this project allows the download.",
		filepath.Join(dir, config.FileName))
}

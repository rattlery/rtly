// Command rtly is the Rattlery client.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/graph"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/initman"
	"github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/login"
	"github.com/rattlery/rtly/internal/lsp"
	"github.com/rattlery/rtly/internal/mcp"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/pkgdir"
	"github.com/rattlery/rtly/internal/progress"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/swap"
	"github.com/rattlery/rtly/internal/toolchain"
	"github.com/rattlery/rtly/internal/verify"
	"golang.org/x/sync/errgroup"
)

const publishValueFlags = 4

const (
	flagVersion     = "--version"
	flagName        = "--name"
	flagYes         = "--yes"
	flagArchive     = "--archive"
	flagFolder      = "--folder"
	flagConfirm     = "--confirm"
	flagRemember    = "--remember"
	flagOffline     = "--offline"
	flagForce       = "--force"
	flagList        = "--list"
	flagTo          = "--to"
	flagBin         = "--bin"
	installArgs     = 7
	rmArgs          = 2
	publishArgs     = 2*publishValueFlags + 2
	addMaxArgs      = 100
	linkArgs        = 2
	recheckArgs     = 2
	infoArgs        = 3
	whyArgs         = 2
	toolchainArgs   = 4
	keyArgs         = 6
	initArgs        = 14
	packMaxArgs     = 20
	maxSelfArgs     = 3
	exitOK          = 0
	exitRefused     = 1
	exitUsage       = 2
	exitVerify      = 3
	exitNetwork     = 4
	exitUnsupported = 5
	exitMissing     = 6
	exitCannotRun   = 7
	exitWeaker      = 8
)

var (
	errUsage       = errors.New("bad usage")
	errUnsupported = errors.New("publishing runs on x86-64 Linux only")
	errAborted     = errors.New("nothing was published: answer y to confirm, or pass --yes")
)

type usageError string

func (e usageError) Error() string { return string(e) }

func (usageError) Is(target error) bool { return target == errUsage }

type env struct {
	stdin    io.Reader
	stdout   io.Writer
	errlog   *log.Logger
	progress io.Writer
	client   *hub.Client

	canPublish bool
}

type command struct {
	run      func(ctx context.Context, deps env, args []string) error
	fallback int
	minArgs  int
	maxArgs  int
}

func commands() map[string]command { //nolint:funlen // a table, one entry per command
	return map[string]command{
		cmdLSP:     {run: lspCmd, fallback: exitRefused, minArgs: 0, maxArgs: lspArgs},
		cmdMCP:     {run: mcpCmd, fallback: exitRefused, minArgs: 1, maxArgs: mcpArgs},
		cmdEditor:  {run: editorCmd, fallback: exitRefused, minArgs: 1, maxArgs: editorArgs},
		cmdLogin:   {run: loginCmd, fallback: exitRefused, minArgs: 0, maxArgs: 1},
		cmdLogout:  {run: logoutCmd, fallback: exitRefused, minArgs: 0, maxArgs: 0},
		cmdInit:    {run: initCmd, fallback: exitRefused, minArgs: 0, maxArgs: initArgs},
		cmdSign:    {run: signCmd, fallback: exitRefused, minArgs: 1, maxArgs: signArgs},
		cmdPack:    {run: packCmd, fallback: exitRefused, minArgs: 0, maxArgs: packMaxArgs},
		cmdPublish: {run: publishCmd, fallback: exitRefused, minArgs: 0, maxArgs: publishArgs},
		cmdClaims:  {run: claimsCmd, fallback: exitRefused, minArgs: 0, maxArgs: claimsArgs},
		cmdLink:    {run: linkCmd, fallback: exitRefused, minArgs: linkArgs, maxArgs: linkArgs + 1},
		cmdUnlink: {
			run: unlinkCmd, fallback: exitRefused, minArgs: linkArgs, maxArgs: linkArgs + 1,
		},
		cmdYank:   {run: yankCmd, fallback: exitRefused, minArgs: 1, maxArgs: maxFlagArgs + 1},
		cmdUnyank: {run: unyankCmd, fallback: exitRefused, minArgs: 1, maxArgs: 1},
		cmdDeprecate: {
			run: deprecateCmd, fallback: exitRefused, minArgs: messageArgs, maxArgs: deprecateArgs,
		},
		cmdUndeprecate: {run: undeprecateCmd, fallback: exitRefused, minArgs: 1, maxArgs: 1},
		cmdAudit:       {run: auditAll, fallback: exitRefused, minArgs: 0, maxArgs: auditArgs},
		cmdRecheck:     {run: recheckCmd, fallback: exitRefused, minArgs: 1, maxArgs: recheckArgs},
		cmdKey:         {run: keyCmd, fallback: exitRefused, minArgs: 1, maxArgs: keyArgs},
		cmdToolchain: {
			run:      toolchainCmd,
			fallback: exitRefused,
			minArgs:  1,
			maxArgs:  toolchainArgs,
		},
		cmdLicenses: {run: licensesCmd, fallback: exitRefused, minArgs: 0, maxArgs: 0},
		cmdSBOM:     {run: sbomCmd, fallback: exitRefused, minArgs: 0, maxArgs: 1},
		cmdCache:    {run: cacheCmd, fallback: exitRefused, minArgs: 0, maxArgs: 1},
		cmdLock:     {run: lockCmd, fallback: exitVerify, minArgs: 0, maxArgs: 1},
		cmdList:     {run: listCmd, fallback: exitRefused, minArgs: 0, maxArgs: 0},
		cmdRemove:   {run: removeCmd, fallback: exitRefused, minArgs: 1, maxArgs: addMaxArgs},
		cmdTidy:     {run: tidyCmd, fallback: exitRefused, minArgs: 0, maxArgs: maxFlagArgs},
		cmdAdd:      {run: addCmd, fallback: exitVerify, minArgs: 1, maxArgs: addMaxArgs},
		cmdUpdate:   {run: updateCmd, fallback: exitVerify, minArgs: 0, maxArgs: addMaxArgs},
		cmdOutdated: {run: outdatedCmd, fallback: exitVerify, minArgs: 0, maxArgs: maxFlagArgs + 1},
		cmdTree:     {run: treeCmd, fallback: exitRefused, minArgs: 0, maxArgs: addMaxArgs},
		cmdWhy:      {run: whyCmd, fallback: exitRefused, minArgs: 1, maxArgs: whyArgs},
		cmdDiff:     {run: diffCmd, fallback: exitVerify, minArgs: diffArgs, maxArgs: diffMaxArgs},
		cmdFetch:    {run: fetchCmd, fallback: exitVerify, minArgs: 0, maxArgs: fetchArgs},
		cmdVendor:   {run: vendorCmd, fallback: exitVerify, minArgs: 0, maxArgs: 1},
		cmdOverride: {run: overrideCmd, fallback: exitRefused, minArgs: 0, maxArgs: overrideArgs},
		cmdDocs:     {run: docsCmd, fallback: exitVerify, minArgs: 0, maxArgs: docsArgs},
		cmdInfo:     {run: infoCmd, fallback: exitVerify, minArgs: 1, maxArgs: infoArgs},
		cmdSearch: {
			run:      searchCmd,
			fallback: exitVerify,
			minArgs:  1,
			maxArgs:  maxSearchArgs + searchFlagArgs,
		},
		cmdBump:       {run: bumpCmd, fallback: exitRefused, minArgs: 1, maxArgs: 1},
		cmdNew:        {run: newCmd, fallback: exitRefused, minArgs: 1, maxArgs: newArgs},
		cmdSelf:       {run: selfCmd, fallback: exitVerify, minArgs: 1, maxArgs: maxSelfArgs},
		cmdWhoami:     {run: whoamiCmd, fallback: exitRefused, minArgs: 0, maxArgs: 0},
		cmdCompletion: {run: completionCmd, fallback: exitUsage, minArgs: 1, maxArgs: 1},
		cmdVerify:     {run: verifyCmd, fallback: exitVerify, minArgs: 0, maxArgs: 0},
		cmdRun:        {run: runCmd, fallback: exitRefused, minArgs: 0, maxArgs: runMaxArgs},
		cmdBuild:      {run: buildCmd, fallback: exitRefused, minArgs: 0, maxArgs: buildArgs},
		cmdTest:       {run: testCmd, fallback: exitRefused, minArgs: 0, maxArgs: runMaxArgs},
		cmdCheck:      {run: checkCmd, fallback: exitRefused, minArgs: 0, maxArgs: runMaxArgs},
		cmdInstall:    {run: installCmd, fallback: exitRefused, minArgs: 0, maxArgs: installArgs},
		cmdUninstall:  {run: uninstallCmd, fallback: exitRefused, minArgs: 1, maxArgs: rmArgs},
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)

	stop()
	os.Exit(code)
}

const noLockHint = "run rtly add <github.com/owner/name> first, or run this in the project folder"

const fetchArgs = 2

var version = "dev"

func buildVersion() string {
	if version != "dev" {
		return version
	}

	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "dev"
	}

	return info.Main.Version
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx = lsp.Relaying(ctx)

	rest, err := takeWitnessKeys(args)
	if err != nil {
		log.New(stderr, "", 0).Println("rtly:", err)

		return exitUsage
	}

	rest, quiet := takeQuiet(rest)
	rest = reordered(rest)

	if quiet {
		ctx = context.WithValue(ctx, quietKey{}, true)

		if len(rest) > 0 && quietable(rest[0]) && !slices.Contains(rest, flagJSON) {
			stdout = warnings{out: stdout}
		}
	}

	rest, restore := takeOffline(rest)
	defer restore()

	rest, restoreCompiler, settings := takeLocalCompiler(rest)
	defer restoreCompiler()

	rest, restoreDownload := takeDownloadCompiler(rest, &settings)
	defer restoreDownload()

	for _, fault := range settings.faults {
		log.New(say.Safe(stderr), "", 0).Println("Note:", fault)
	}

	if settings.badLocal != nil {
		ctx = context.WithValue(ctx, badLocalKey{}, settings.badLocal)
	}

	ctx = noQuestions(ctx, rest)

	rest = plainVersions(rest)

	word := commandWord(rest)

	restoreStats := quietStats(settings)
	defer restoreStats()

	agent.Start("rtly", buildVersion(), word)

	if offlineStop(word, stderr) {
		return exitNetwork
	}

	code := warned(ctx, rest, stdin, stdout, stderr)
	// verify says it itself, as part of one line on what it left out.
	if word != cmdVerify {
		sayNotAsked(word, stderr)
	}

	return code
}

func quietStats(settings userSettings) func() {
	if settings.stats {
		return func() {}
	}

	return setForRun(agent.NoStatsEnv)
}

// reordered turns the other accepted spellings into the usual one.
func reordered(args []string) []string {
	if len(args) > 1 && args[0] == flagJSON {
		args = append(slices.Clone(args[1:]), flagJSON)
	}

	if len(args) > 0 && args[0] == cmdSelf+"-"+cmdUpdate {
		args = append([]string{cmdSelf, cmdUpdate}, args[1:]...)
	}

	// diff reads its names and versions by place.
	if len(args) > 0 && args[0] == cmdDiff {
		rest, flagged := takeGateFlag(args)
		if flagged != "" {
			args = rest
			args = append(args, string(flagged))
		}
	}

	return args
}

func commandWord(args []string) string {
	if len(args) == 0 {
		return ""
	}

	entry, known := docFor(args[0])
	if !known {
		return ""
	}

	return entry.name
}

func dispatch(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	code, handled := early(
		args,
		painted(args, stdout),
		log.New(say.Safe(painted(args, stderr)), "", 0),
	)
	if handled {
		return code
	}

	leave := enterProject(args[0], stderr)
	defer leave()

	if projectCommand(args[0]) {
		for _, warning := range projectWarnings(".") {
			say.Printf(say.Safe(painted(args, stderr)), "Warning: %s.\n", warning)
		}
	}

	switch {
	case mayInstall(args):
		sayIgnoredOverrides(say.Safe(painted(args, stderr)), ".")
	case vouches(args[0]):
		sayOverrideState(say.Safe(painted(args, stderr)), ".")
	default:
	}

	for _, warning := range linkWarnings(".", written(args)...) {
		say.Printf(say.Safe(painted(args, stderr)), "Warning: %s.\n", warning)
	}

	if wantsReply(args) {
		return replied(ctx, args, stdin, stdout, stderr)
	}

	if addsFailure(args) {
		return failedInJSON(ctx, args, stdin, stdout, stderr)
	}

	return perform(ctx, args, stdin, stdout, stderr, nil)
}

func vouches(name string) bool {
	return slices.Contains(
		[]string{cmdLock, cmdVerify, cmdAudit, cmdRecheck, cmdSBOM, cmdLicenses}, name,
	)
}

func runKept(ctx context.Context, cmd command, deps env, args []string) error {
	err := cmd.run(ctx, deps, args[1:])

	if mayInstall(args) {
		renewOverrides(deps)
	}

	var unwired notWiredError
	if err == nil || errors.As(err, &unwired) {
		if !nothingFetched(args) {
			keepBazelOut(deps, args)
		}

		linkToolchain(ctx, deps, args)
	}

	return err
}

func perform(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	stdout, stderr io.Writer,
	reply map[string]any,
) int {
	errlog := log.New(say.Safe(painted(shownArgs(args, reply), stderr)), "", 0)

	if args[0] == flagVersion || args[0] == "-V" {
		args = []string{cmdVersion}
	}

	hubErr := hub.CheckEnv()
	if hubErr != nil && args[0] != cmdVersion {
		return usageStop(errlog, reply, hubErr.Error())
	}

	ctx, stopWatch := watched(ctx, args[0], stderr)
	defer stopWatch()

	code, handled := builtin(ctx, args, stdout)
	if handled {
		return code
	}

	args, argsErr := namedArgs(errlog, args)
	if argsErr != nil {
		return usageStop(errlog, reply, heldHint(ctx, hub.New().Base, args, argsErr).Error())
	}

	cmd := commands()[args[0]]
	client := notingClient(ctx, stderr)

	ctx, stop := context.WithCancel(ctx)
	defer stop()

	waiting, stdin := lsp.UntilStdinCloses(ctx, stop, stdin)
	runErr := tendedAlone(ctx, waiting, args, say.Safe(stderr), func() error {
		deps := env{
			stdin:      stdin,
			stdout:     replyInto(say.Safe(painted(shownArgs(args, reply), stdout)), reply),
			errlog:     errlog,
			client:     client,
			canPublish: hostCanPublish(ctx),
			progress:   progressFor(ctx, stderr),
		}

		return runRated(ctx, cmd, deps, args)
	})

	err := heldHint(ctx, client.Base, args, betterError(ctx, client.Base, args, runErr))

	code = conclude(args[0], client.Base, errlog, reply, cmd.fallback, err)
	sayOldLock(args[0], say.Safe(stderr))

	if code == exitOK && reply == nil {
		announce(ctx, args, stdout, stderr)
	}

	return code
}

func namedArgs(errlog *log.Logger, args []string) ([]string, error) {
	sayShortNames(errlog, args)

	return checkedArgs(args)
}

func runRated(ctx context.Context, cmd command, deps env, args []string) error {
	rating := context.WithValue(ctx, ratedKey{}, new(bool))
	defer sayRated(rating, deps)

	disputes := new(fetch.Undecided)
	defer disputes.Tell(deps.errlog.Writer())

	return runNamed(disputes.Gather(rating), cmd, deps, args)
}

// shownArgs puts back the --json a reply was taken for, so that nothing is painted.
func shownArgs(args []string, reply map[string]any) []string {
	if reply == nil {
		return args
	}

	return append(slices.Clone(args), flagJSON)
}

func notingClient(ctx context.Context, stderr io.Writer) *hub.Client {
	client := hub.New()
	if isQuiet(ctx) {
		return client
	}

	client.Note = func(line string) { say.Printf(say.Safe(stderr), "%s\n", line) }

	return client
}

func progressFor(ctx context.Context, stderr io.Writer) io.Writer {
	if isQuiet(ctx) {
		return nil
	}

	return progressOut(stderr)
}

func usageStop(errlog *log.Logger, reply map[string]any, message string) int {
	errlog.Println("rtly:", message)
	putError(reply, message, exitUsage)

	return exitUsage
}

func conclude(
	name, base string,
	errlog *log.Logger,
	reply map[string]any,
	fallback int,
	err error,
) int {
	err = dropRevoked(name, keep.Default(base), err)
	if err != nil {
		errlog.Println("rtly:", err)
	}

	code := finish(name, err, fallback)
	if err != nil {
		putFailure(reply, err, code)
		putProblemsCode(reply, err)
	}

	return code
}

func early(args []string, stdout io.Writer, errlog *log.Logger) (int, bool) {
	if len(args) > 0 && args[0] == cmdComplete {
		return printCompletions(say.Safe(stdout), args[1:]), true
	}

	return quickHelp(args, stdout, errlog)
}

func printCompletions(stdout io.Writer, words []string) int {
	for _, word := range completeCmd(words) {
		say.Printf(stdout, "%s\n", word)
	}

	return exitOK
}

func newFetch(deps env) (*fetch.Client, error) {
	client, err := fetch.New(deps.client.Base)
	if err != nil {
		return nil, err //nolint:wrapcheck // worded by fetch
	}

	client.Progress = deps.progress
	client.Notes = deps.stdout

	if deps.errlog != nil {
		client.Warnings = deps.errlog.Writer()
	}

	return client, nil
}

func progressOut(stderr io.Writer) io.Writer {
	if under := say.Raw(stderr); progress.Terminal(under) {
		return under
	}

	return nil
}

func recheckExit(err error) (int, bool) {
	switch {
	case errors.Is(err, errNoRecheck), errors.Is(err, errNoAntt), errors.Is(err, errNoBazel),
		errors.Is(err, errNoGCC), errors.Is(err, toolchain.ErrNoWorkspace):
		return exitUnsupported, true
	case errors.Is(err, errCannotRun), errors.Is(err, errStopped),
		errors.Is(err, errNotChecked):
		return exitCannotRun, true
	case errors.Is(err, toolchain.ErrVerify):
		return exitVerify, true
	default:
		return 0, false
	}
}

func unsupportedHere(name string, err error) bool {
	if errors.Is(err, errInstallHost) {
		return true
	}

	builds := []string{cmdInstall, cmdRun, cmdBuild, cmdTest, cmdCheck}

	return slices.Contains(builds, name) &&
		(errors.Is(err, claims.ErrNoPrograms) || errors.Is(err, claims.ErrNoAntt))
}

// noVerdict is a run that says nothing about the package, which is not a refusal.
func noVerdict(name string, err error) bool {
	if errors.Is(err, errStopped) {
		return name == cmdTest || name == cmdCheck
	}

	return errors.Is(err, errUnevaluated) && name == cmdTest
}

func finish(name string, err error, fallback int) int {
	if errors.As(err, new(weakerError)) {
		return exitWeaker
	}

	if code, ok := recheckExit(err); ok && name == cmdRecheck {
		return code
	}

	if unsupportedHere(name, err) {
		return exitUnsupported
	}

	if noVerdict(name, err) {
		return exitCannotRun
	}

	switch name {
	case cmdAdd,
		cmdInstall,
		cmdRun,
		cmdBuild,
		cmdTest,
		cmdCheck,
		cmdUninstall,
		cmdFetch,
		cmdVendor,
		cmdVerify,
		cmdRemove,
		cmdTidy,
		cmdUpdate,
		cmdOutdated,
		cmdTree,
		cmdWhy,
		cmdDiff,
		cmdSearch,
		cmdSelf,
		cmdInfo,
		cmdDocs,
		cmdRecheck,
		cmdAudit,
		cmdList,
		cmdLock,
		cmdCache,
		cmdLicenses,
		cmdSBOM:
		if errors.Is(err, errUsage) {
			return exitUsage
		}

		return fetch.ExitCode(err)
	}

	return exitCode(err, fallback)
}

// checkedArgs gives args with their package names in full, and what is wrong with them.
func checkedArgs(args []string) ([]string, error) {
	args, err := readNames(args)
	if err != nil {
		return args, err
	}

	msg, bad := badArgs(args[0], len(args)-1)
	if bad {
		return args, usageError(hinted(args, msg))
	}

	return args, nil
}

func badArgs(name string, count int) (string, bool) {
	cmd, ok := commands()[name]
	entry, _ := docFor(name)

	switch {
	case !ok || count > cmd.maxArgs:
		return extraMessage(entry), true
	case count < cmd.minArgs:
		return missingMessage(entry), true
	}

	return "", false
}

type adapter struct{ busy *sync.Mutex }

// mcpContext marks a command that an assistant runs through the MCP server.
func mcpContext(ctx context.Context) context.Context {
	return fetch.Relayed(context.WithValue(ctx, mcpKey{}, true))
}

//nolint:gocritic // nonamedreturns forbids the names it asks for
func (a adapter) Run(
	ctx context.Context, dir string, args []string,
) (string, int) {
	a.busy.Lock()
	defer a.busy.Unlock()

	back, err := os.Getwd()
	if err != nil {
		return err.Error(), exitRefused
	}

	err = os.Chdir(dir)
	if err != nil {
		return err.Error(), exitUsage
	}

	defer func() { _ = os.Chdir(back) }() //nolint:errcheck // the folder it just came from

	var out, said bytes.Buffer

	errs := &out
	if slices.Contains(args, flagJSON) {
		errs = &said
	}

	code := dispatch(
		mcpContext(ctx),
		args,
		strings.NewReader(""),
		&out,
		errs,
	)
	if out.Len() == 0 {
		return said.String(), code
	}

	return withWarnings(out.Bytes(), said.String()), code
}

func builtin(ctx context.Context, args []string, raw io.Writer) (int, bool) {
	stdout := say.Safe(raw)

	switch {
	case args[0] == cmdVersion && len(args) == 1:
		log.New(stdout, "", 0).Println("rtly", buildVersion())

		return exitOK, true
	case args[0] == cmdDoctor && doctorArgs(args[1:]):
		return doctorCmd(ctx, args[1:], say.Safe(painted(args, raw))), true
	case args[0] == cmdMCP && len(args) == 1:
		return mcp.Command(ctx, buildVersion(), adapter{busy: &sync.Mutex{}}), true
	}

	return 0, false
}

func exitCode(err error, fallback int) int {
	var refused *hub.RefusedError

	var netErr net.Error

	var netFail *hub.NetworkError

	var badReceipt *receiptError

	switch {
	case err == nil:
		return exitOK
	case errors.As(err, &badReceipt):
		return exitVerify
	case errors.Is(err, errUnsupported), errors.Is(err, claims.ErrNoAntt),
		errors.Is(err, claims.ErrNoBazel), errors.Is(err, claims.ErrNoPrograms):
		return exitUnsupported
	case errors.Is(err, errAborted), errors.Is(err, errUsage):
		return exitUsage
	case errors.As(err, &netFail), errors.As(err, &netErr) && !diskError(netErr):
		return exitNetwork
	case errors.As(err, &refused), refusedLocally(err):
		return exitRefused
	default:
		return toolchainExit(err, fallback)
	}
}

// diskError tells a file system's errno, which also satisfies net.Error, from a network one.
func diskError(err net.Error) bool {
	_, bare := err.(syscall.Errno)

	return bare
}

func toolchainExit(err error, fallback int) int {
	switch {
	case errors.Is(err, toolchain.ErrUnsupported):
		return exitUnsupported
	case errors.Is(err, toolchain.ErrVerify):
		return exitVerify
	case errors.Is(err, toolchain.ErrUsage):
		return exitUsage
	case errors.Is(err, toolchain.ErrNetwork):
		return exitNetwork
	case errors.Is(err, errStdStopped):
		return exitCannotRun
	default:
		return fallback
	}
}

func refusedLocally(err error) bool {
	for _, target := range []error{
		pack.ErrNoManifest, pack.ErrSpelled, pack.ErrUnsafe, claims.ErrBad, claims.ErrRefused,
		login.ErrDenied, login.ErrOIDCPermission, login.ErrGitLabToken, errRevoked,
	} {
		if errors.Is(err, target) {
			return true
		}
	}

	return false
}

type revokedError struct{}

func (revokedError) Error() string {
	return "Your saved login was revoked or has expired. Run rtly login --remember again."
}

var errRevoked error = revokedError{}

func dropRevoked(name string, store *keep.Store, err error) error {
	var refused *hub.RefusedError
	if name == cmdLogin || name == cmdLogout || login.InCI(os.Getenv) ||
		!errors.As(err, &refused) || refused.Status != http.StatusUnauthorized {
		return err
	}

	_, saved := store.Load()
	if !saved {
		return err
	}

	_ = store.Delete() //nolint:errcheck // the message is the same whether or not the delete worked

	return errRevoked
}

func newLogin(client *hub.Client, out io.Writer) *login.Login {
	runner := login.New(client, agent.Client(nil), os.Getenv, out)
	runner.Keep = keep.Default(client.Base)

	return runner
}

func loginCmd(ctx context.Context, deps env, args []string) error {
	runner := newLogin(deps.client, deps.stdout)

	if len(args) > 0 && args[0] != flagRemember {
		return usageError("login takes only --remember. Usage: rtly login [--remember]")
	}

	runner.Remember = len(args) == 1

	_, err := runner.Pass(ctx)
	if err != nil {
		return err //nolint:wrapcheck // the login error is already worded for the user
	}

	if runner.Remember {
		say.Printf(
			deps.stdout,
			"Logged in. This device stays logged in until you run rtly logout.\n",
		)

		return nil
	}

	say.Printf(
		deps.stdout,
		"Login works. A plain login lasts 15 minutes, so use rtly login --remember to stay logged in.\n",
	)

	return nil
}

func logoutCmd(ctx context.Context, deps env, _ []string) error {
	store := keep.Default(deps.client.Base)

	entry, ok := store.Load()
	deps.put("logged_out", ok)

	if !ok {
		say.Printf(deps.stdout, "No remembered login on this device.\n")

		return nil
	}

	err := deps.client.Logout(ctx, entry.Pass)

	var refused *hub.RefusedError

	revoked := errors.As(err, &refused) && refused.Status == http.StatusUnauthorized
	if err != nil && !revoked {
		return err //nolint:wrapcheck // hub errors are typed
	}

	err = store.Delete()
	if err != nil {
		return err //nolint:wrapcheck // worded by keep
	}

	say.Printf(deps.stdout, "Logged out. This device's login is revoked.\n")

	return nil
}

func addCmd(ctx context.Context, deps env, args []string) error {
	dry := slices.Contains(args, flagDryRun)
	if slices.Contains(args, flagDev) {
		ctx = withDev(ctx)
	}

	args = slices.DeleteFunc(slices.Clone(args), func(arg string) bool {
		return arg == flagDryRun || arg == flagDev
	})

	ctx, specs, err := addSpecs(ctx, args)
	if err != nil {
		return err
	}

	ctx = fetch.ShareKeys(withNewest(ctx, specs))
	specs = readShorthand(deps.stdout, specs)

	err = checkAddSpecs(specs)
	if err != nil {
		return err
	}

	warnOutsideProject(deps.stdout)

	specs = lastOfEach(deps, specs)
	ctx, compilers := checkingCompilers(ctx)
	add, verb := addAll, "now depends"

	if dry {
		add, verb = previewAdd, "would depend"
	}

	_, lockErr := os.Stat(lock.FileName)
	firstUse := errors.Is(lockErr, os.ErrNotExist)

	err = add(ctx, deps, specs)
	if err == nil {
		wireAdded(ctx, deps)

		warnLockRows(ctx, deps)
		compilers.say(deps)
		warnSelf(deps, specs, verb)

		if firstUse && !dry && !deps.canPublish {
			say.Printf(deps.stdout, "  %s\n", needsLinux)
		}

		err = notWired(ctx)
	}

	return err
}

func checkAddSpecs(specs []string) error {
	if len(specs) == 0 {
		entry, _ := docFor(cmdAdd)

		return usageError(missingMessage(entry))
	}

	for _, text := range specs {
		_, err := parseRequest(text)
		if err != nil {
			return err
		}
	}

	return nil
}

func warnSelf(deps env, specs []string, verb string) {
	data, err := os.ReadFile(pack.ManifestFile)
	if err != nil {
		return
	}

	data, err = swap.Text(data)
	if err != nil {
		return
	}

	names := namesInManifest(data)
	if len(names) == 0 || names[0] == "" {
		return
	}

	for _, text := range specs {
		want, err := parseRequest(text)
		if err == nil && lock.Moved(want.name) == lock.Moved(names[0]) {
			warn(deps, []string{
				"this project is " + want.name + " itself, so it " + verb + " on itself",
			})
		}
	}
}

// lastOfEach keeps the last request for a package named twice, so no version flips in between.
func lastOfEach(deps env, specs []string) []string {
	last := map[string]string{}
	names := make([]string, 0, len(specs))

	for _, text := range specs {
		want, err := parseRequest(text)
		if err != nil {
			return specs
		}

		if _, seen := last[want.name]; !seen {
			names = append(names, want.name)
		}

		last[want.name] = text
	}

	if len(names) == len(specs) {
		return specs
	}

	out := make([]string, 0, len(names))
	for _, name := range names {
		out = append(out, last[name])
	}

	say.Printf(deps.stdout, "A package is named twice, so rtly takes the last: %s.\n",
		strings.Join(out, " "))

	return out
}

func sayPinned(deps env, want request) {
	if want.exact == "" || want.rng == "" {
		return
	}

	say.Printf(
		deps.stdout,
		"rtly.toml pins %s to exactly %s. For newer compatible versions too: rtly add \"%s@^%s\"\n",
		want.name, want.exact, want.name, want.exact,
	)
}

// addTo installs a locked package and what it needs.
func addTo(ctx context.Context, deps env, client *fetch.Client, spec string) error {
	_, err := config.Load(".")
	if err != nil {
		return fetch.Fail(fetch.ErrUsage, err.Error()) //nolint:wrapcheck // worded by config
	}

	all, err := addTree(ctx, client, spec, false)
	if err != nil {
		return err
	}

	reportPackages(ctx, deps, client, all, slices.Repeat([]string{"Installed"}, len(all)))

	return nil
}

func reportAdded(
	ctx context.Context, deps env, client *fetch.Client, all []fetch.Result, before lock.File,
) {
	reportPackages(ctx, deps, client, all, addedVerbs(before, all))

	if len(all) > 0 && all[0].Name == toolchain.Package && deps.canPublish {
		how := "For those, run: " + installToolchain
		if agent.LocalCompiler() {
			how = "rtly uses your own: " + claims.SetOwn
		}

		say.Printf(deps.stdout, "This does not install rattle and antt. %s\n", how)
	}
}

const alreadyAdded = "Already added"

// addedVerbs says for each result whether it is new, already there or at another version.
func addedVerbs(before lock.File, all []fetch.Result) []string {
	verbs := make([]string, len(all))

	for idx := range all {
		res := &all[idx]
		old, found := before.Find(res.Name)

		switch {
		case found && old.Version != res.Version:
			verbs[idx] = "Locked"
		case found && (old.Direct || idx > 0):
			verbs[idx] = alreadyAdded
		default:
			verbs[idx] = "Added"
		}
	}

	return verbs
}

// addedReport is what was read about one added package.
type addedReport struct {
	line  string
	build addedBuild
	got   standing
	clean bool
}

func readReports(ctx context.Context, client *fetch.Client, all []fetch.Result) []addedReport {
	read := make([]addedReport, len(all))

	var group errgroup.Group

	group.SetLimit(searchReads)

	for idx := range all {
		group.Go(func() error {
			one := &read[idx]
			one.line, one.got, one.clean = addedLine(ctx, client, &all[idx])
			one.build = readAdded(ctx, client, all[idx].Name, all[idx].Version)

			return nil
		})
	}

	_ = group.Wait() //nolint:errcheck // a failed read is said in the line

	return read
}

func reportPackages(
	ctx context.Context, deps env, client *fetch.Client, all []fetch.Result, verbs []string,
) {
	rows := addedJSON(all)
	read := readReports(ctx, client, all)

	var odd oddLicences

	for idx := range all {
		res := &all[idx]
		line, got := read[idx].line, read[idx].got
		rows[idx][trustTierKey] = shownTier(res.TrustTier, got)

		if code := read[idx].build.code; code != nil {
			rows[idx][buildKey] = code
		}

		odd.note(rows[idx], res)

		if verbs[idx] == alreadyAdded {
			rows[idx]["already_present"] = true
		}

		deps.add("added", rows[idx])

		if idx > 0 {
			line += " (needed by " + all[0].Name + ")"
		}

		say.Printf(deps.stdout, "%s %s\n", would(ctx, verbs[idx]), line)

		warnAdded(ctx, deps, client, res, got)
		read[idx].build.say(deps.stdout, res.Name)
	}

	odd.say(deps.stdout)

	if !slices.ContainsFunc(read, func(one addedReport) bool { return !one.clean }) {
		return
	}

	rated, kept := ctx.Value(ratedKey{}).(*bool)
	if !kept {
		say.Printf(deps.stdout, ratingsLine)

		return
	}

	*rated = true
}

func warnAdded(
	ctx context.Context, deps env, client *fetch.Client, res *fetch.Result, got standing,
) {
	if unproved(got) {
		say.Printf(deps.stdout, "Warning: %s is not proved: %s.\n", res.Name, got.Proof)
	}

	printNotices(ctx, deps, client, res.Name, res.Version)

	if res.Imported {
		say.Printf(
			deps.stdout,
			"Warning: %s was imported, not submitted by its author. Nobody who wrote it has vouched for it here.\n",
			res.Name,
		)
	}
}

// oddLicences are the packages under a licence neither OSI nor FSF approves, by licence.
type oddLicences struct {
	packages map[string][]string
	order    []string
}

func (o *oddLicences) note(row map[string]any, res *fetch.Result) {
	licence := graph.License(".", res.Name, res.Version)
	if !manifest.Unapproved(licence) {
		return
	}

	name := res.Name + "@" + res.Version
	row["licence_note"] = licenceText([]string{name}, licence)

	if o.packages == nil {
		o.packages = map[string][]string{}
	}

	if o.packages[licence] == nil {
		o.order = append(o.order, licence)
	}

	o.packages[licence] = append(o.packages[licence], name)
}

func (o *oddLicences) say(out io.Writer) {
	for _, licence := range o.order {
		sayNote(out, licenceText(o.packages[licence], licence))
	}
}

func licenceText(names []string, licence string) string {
	has, its := " has", "its"
	if len(names) > 1 {
		has, its = " have", "their"
	}

	return strings.Join(names, ", ") + has + " licence " + licence +
		", which is not OSI or FSF approved: read " + its + " terms."
}

func sayNote(out io.Writer, note string) {
	say.Printf(out, "Note: %s\n", note)
}

const ratingsLine = "rtly help trust explains these ratings.\n"

// ratedKey holds whether a package was rated, so the line on ratings is said once.
type ratedKey struct{}

func sayRated(ctx context.Context, deps env) {
	rated, kept := ctx.Value(ratedKey{}).(*bool)
	if kept && *rated {
		*rated = false

		say.Printf(deps.stdout, ratingsLine)
	}
}

type addKind int

const (
	addDirect addKind = iota
	addTogether
)

func addTree(
	ctx context.Context, client *fetch.Client, text string, direct bool,
) ([]fetch.Result, error) {
	before, err := lock.Read(".")
	if err != nil {
		return nil, fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	also := client.BeforeLock
	defer func() { client.BeforeLock = also }()

	// MODULE.bazel before rtly.lock: lock --check reports a run that is stopped between them.
	client.BeforeLock = func(all []fetch.Result) error {
		if also != nil {
			alsoErr := also(all)
			if alsoErr != nil {
				return alsoErr
			}
		}

		return updateBazel(slices.DeleteFunc(slices.Clone(all), func(res fetch.Result) bool {
			old, found := before.Find(res.Name)

			return !found || old.Version == res.Version
		}))
	}

	all, err := client.AddTree(ctx, ".", text, direct)

	return all, err //nolint:wrapcheck // worded by fetch
}

func addWith(ctx context.Context, deps env, text string, kind addKind) error {
	_, err := config.Load(".")
	if err != nil {
		return fetch.Fail(fetch.ErrUsage, err.Error()) //nolint:wrapcheck // worded by config
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	client.Reuse = true

	return addChange(ctx, deps, client, text, kind)
}

func addChange(
	ctx context.Context, deps env, client *fetch.Client, asked string, kind addKind,
) error {
	text, want, err := planFor(ctx, client, asked)
	if err != nil {
		return err
	}

	work, err := beginChange(ctx, deps, client)
	if err != nil {
		return err
	}

	work.stays[want.name] = want.rng

	var (
		all  []fetch.Result
		held bytes.Buffer
	)

	// addAll already saved the project for a package added together with others.
	guard := orAsBefore
	if kind == addTogether {
		guard = func(change func() error) error { return change() }
	}

	err = guard(func() error {
		var addErr error

		client.Asked = map[string]string{want.name: want.rng}
		// rtly.toml first: lock --check reports a run that is stopped before rtly.lock.
		client.BeforeLock = func(all []fetch.Result) error { return recordWant(all[0].Name, want.rng) }
		all, addErr = addTree(ctx, client, text, true)
		client.Asked, client.BeforeLock = nil, nil

		if addErr != nil {
			return addErr
		}

		addErr = recordAdded(ctx, &held, &all[0], want.rng)
		if addErr != nil {
			return addErr
		}

		return work.finish(ctx, client)
	})
	if err != nil {
		return err
	}

	say.Printf(deps.stdout, "%s", held.String())
	reportAdded(ctx, deps, client, all, work.before)
	work.report(ctx, deps, client, work.told(all)...)
	sayPinned(deps, want)

	if kind == addDirect && !isDry(ctx) || bazel.IsProject(".") {
		useOrWire(ctx, deps, &all[0])
	}

	return wireAnyway(ctx, deps, kind, sayHeld(ctx, deps, client, asked, all[0].Version, want.rng))
}

func markIndirect(file lock.File, name string) error {
	// Writes the dependencies line first, so an emptied list is not read as a missing one.
	err := graph.Record(".", name)
	if err != nil {
		return fmt.Errorf("rtly.toml: %w", err)
	}

	for i := range file.Packages {
		if file.Packages[i].Name == name {
			file.Packages[i].Direct = false
		}
	}

	err = lock.Write(".", file)
	if err != nil {
		return fmt.Errorf("lock: %w", err)
	}

	return nil
}

func namesToRemove(file lock.File, args []string) ([]string, error) {
	names, err := removeNames(file, args)
	if err != nil {
		return nil, err
	}

	for _, name := range names {
		if _, found := file.Find(name); !found {
			return nil, fetch.Fail( //nolint:wrapcheck // worded by fetch
				fetch.ErrRefused,
				name+" is not in rtly.lock",
			)
		}
	}

	return names, nil
}

func removeCmd(ctx context.Context, deps env, args []string) error {
	file, err := readLock()
	if err != nil {
		return err
	}

	rest := removeLeftovers(deps, file, args)
	if len(rest) == 0 && len(args) > 0 {
		return nil
	}

	names, err := namesToRemove(file, rest)
	if err != nil {
		return err
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	work, err := beginChange(ctx, deps, client)
	if err != nil {
		return err
	}

	err = orAsBefore(func() error {
		dropErr := dropNames(file, names)
		if dropErr != nil {
			return dropErr
		}

		finishErr := work.finish(ctx, client)
		if finishErr != nil {
			return finishErr
		}

		return errors.Join(
			dropOverrides(deps, slices.Concat(names, work.gone())),
			dropEmptyRegistries(),
		)
	})
	if err != nil {
		return err
	}

	dropped := work.gone()

	reportRemoved(deps, names, dropped, work.whole)
	unwire(deps, work.before, slices.Concat(names, dropped))
	reportUses(deps, work.before, slices.Concat(names, dropped))
	work.report(ctx, deps, client, dropped...)

	return nil
}

func dropNames(file lock.File, names []string) error {
	for _, name := range names {
		err := markIndirect(file, name)
		if err != nil {
			return err
		}

		err = forgetInProject(name)
		if err != nil {
			return err
		}
	}

	for _, name := range names {
		_, err := graph.Remove(".", name)
		if err != nil {
			return fmt.Errorf("remove files: %w", err)
		}
	}

	return nil
}

func removeNames(file lock.File, args []string) ([]string, error) {
	names := make([]string, 0, len(args))

	for _, arg := range args {
		err := lockedName(file, arg)
		if err != nil {
			return nil, err
		}

		spec, err := fetch.ParseSpec(arg)
		if err != nil {
			return nil, usageError(err.Error())
		}

		if spec.Version != "" {
			return nil, usageError(
				"remove takes github.com/owner/name, such as github.com/acme/widgets",
			)
		}

		if !slices.Contains(names, spec.Full()) {
			names = append(names, spec.Full())
		}
	}

	return names, nil
}

func reportRemoved(deps env, names, dropped []string, whole bool) {
	deps.put("removed", append([]string{}, dropped...))

	for _, name := range names {
		switch {
		case slices.Contains(dropped, name):
			say.Printf(deps.stdout, "Removed %s\n", name)
		case !whole:
			say.Printf(
				deps.stdout,
				"%s is out of rtly.toml but stays in rtly.lock until rtly sees whether another "+
					"package needs it.\n",
				name,
			)
		default:
			say.Printf(
				deps.stdout,
				"%s is no longer a direct dependency but stays: another package needs it.\n",
				name,
			)
		}
	}

	for _, other := range dropped {
		if !slices.Contains(names, other) {
			say.Printf(deps.stdout, "Removed %s (nothing needs it now)\n", other)
		}
	}
}

// reportUses names each BUILD line that bazel now fails on.
func reportUses(deps env, before lock.File, names []string) {
	slices.Sort(names)

	for _, name := range slices.Compact(names) {
		row, found := before.Find(name)
		if !found {
			continue
		}

		for _, use := range bazel.Uses(".", row.ModuleName()) {
			say.Printf(
				deps.stdout,
				"Warning: %s line %d still uses %q: take it out, or bazel fails.\n",
				use.File, use.Line, use.Label,
			)
		}
	}
}

func forgetInProject(name string) error {
	err := config.RemoveDependency(".", name)
	if err != nil {
		return fmt.Errorf("rtly.toml: %w", err)
	}

	err = bazel.Remove(".", name)
	if err != nil {
		return fmt.Errorf("bazel: %w", err)
	}

	return nil
}

func dropEmptyRegistries() error {
	//nolint:errcheck // no .bazelrc holds no line
	rc, _ := os.ReadFile(bazelRC)
	asNew := bazel.TestOutput + strings.Join(bazel.RegistryLines(), "\n") + "\n"

	if strings.Contains(strings.ReplaceAll(string(rc), "\r\n", "\n"), asNew) {
		return nil
	}

	left, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	if len(left.Packages) > 0 {
		return nil
	}

	err = bazel.DropRegistries(".")
	if err != nil && !errors.Is(err, bazel.ErrLinkedRC) {
		return fmt.Errorf("bazel: %w", err)
	}

	return nil
}

func recordAdd(ctx context.Context, out io.Writer, res *fetch.Result) error {
	// dev_dependency has no other place to live than MODULE.bazel.
	if isDev(ctx) && !bazel.IsProject(".") {
		err := swap.File(moduleFile, nil, newFilePerm)
		if err != nil {
			return fmt.Errorf("bazel: %w", err)
		}

		say.Printf(out, "%s MODULE.bazel to record the dev dependency.\n", would(ctx, "Wrote"))
	}

	if bazel.IsProject(".") {
		err := addToBazel(ctx, out, res)
		if err != nil {
			return err
		}
	}

	err := markDev(ctx, out, res)
	if err != nil {
		return err
	}

	err = graph.Record(".", res.Name)
	if err != nil {
		return fmt.Errorf("rtly.toml: %w", err)
	}

	return nil
}

func addToBazel(ctx context.Context, out io.Writer, res *fetch.Result) error {
	lines, err := bazel.MissingLines(".")
	if err == nil {
		err = bazel.Add(".", res.Name, res.Version)
	}

	said := would(ctx, "Added") + " to .bazelrc"
	if errors.Is(err, bazel.ErrLinkedRC) {
		said, err = "Warning: .bazelrc is a link that leaves the project, so add this line to it", nil
	}

	if err != nil {
		return fmt.Errorf("bazel: %w", err)
	}

	for _, line := range lines {
		say.Printf(out, "%s: %s\n", said, line)
	}

	return nil
}

const yourTarget = "your target"

func reportLabel(out io.Writer, res *fetch.Result, example, dependent string) {
	if !bazel.IsProject(".") {
		return
	}

	owner, name := lock.SplitName(res.Name)

	dir := filepath.Join(".rtly", "pkgs", owner, name, res.Version)

	targets, err := claims.Libraries(dir)
	if err != nil || len(targets) == 0 {
		say.Printf(
			out,
			"Next: pick a target in %s and add \"@%s//<folder>:<target>\" to the deps of yours.\n",
			filepath.ToSlash(dir),
			res.ModuleName(),
		)

		return
	}

	for i, target := range targets {
		targets[i] = strconv.Quote("@" + res.ModuleName() + target)
	}

	if len(targets) == 1 {
		say.Printf(out, "Use it in a BUILD file: add %s to the deps of %s, "+
			"next to the ones it has.\n", targets[0], dependent)
	} else {
		sayManyLibraries(out, targets, filepath.ToSlash(dir), dependent)
	}

	sayInCode(out, res.Name, example)
}

const shownLibraryLabels = 3

func sayManyLibraries(out io.Writer, targets []string, dir, dependent string) {
	say.Printf(out, "Nothing was added to your BUILD files. This package has %d libraries, "+
		"so add only the ones you need to the deps of %s.\n", len(targets), dependent)

	shown := targets[:min(len(targets), shownLibraryLabels)]
	say.Printf(out, "Such as, next to the deps it already has: %s\n", strings.Join(shown, ", "))

	if more := len(targets) - len(shown); more == 1 {
		say.Printf(out, "The other one is in the BUILD files under %s\n", dir)
	} else if more > 1 {
		say.Printf(out, "The other %d are in the BUILD files under %s\n", more, dir)
	}
}

// warnOutsideProject says when a folder above already is the project rtly add looks like it is for.
func warnOutsideProject(out io.Writer) {
	here, err := filepath.Abs(".")
	if err != nil || isRoot(here) {
		return
	}

	for dir := filepath.Dir(here); ; dir = filepath.Dir(dir) {
		if isRoot(dir) {
			say.Printf(
				out,
				"Warning: %s has a project with no rtly files yet, "+
					"so this starts a new rtly.lock here. Run rtly add in %s to add to that project.\n",
				dir, dir,
			)

			return
		}

		if dir == filepath.Dir(dir) {
			return
		}
	}
}

func isRoot(dir string) bool {
	_, err := os.Stat(lock.Path(dir))

	return err == nil || bazel.IsProject(dir)
}

func strayArgs(name string, args []string) error {
	if len(args) == 0 {
		return nil
	}

	entry, _ := docFor(name)

	if !strings.HasPrefix(args[0], "-") {
		return usageError(fmt.Sprintf(
			"%s takes no argument %q. Usage: %s", name, args[0], entry.usageLine(),
		))
	}

	return usageError(fmt.Sprintf("unknown flag %s. Usage: %s", args[0], entry.usageLine()))
}

// entryError names the lock entry, unless the fault is in rtly.toml.
func entryError(name, version string, err error) error {
	if errors.Is(err, config.ErrFormat) {
		return err
	}

	return fmt.Errorf("rtly.lock entry %s@%s: %w", name, version, err)
}

func vendorCmd(ctx context.Context, deps env, args []string) error {
	err := strayArgs(cmdVendor, args)

	deps.put("vendored", 0)
	deps.put("folder", fetch.VendorPath)
	deps.put("removed", 0)

	if err != nil || saidNoProject(deps) {
		return err
	}

	file, err := readLock()
	if err != nil {
		return err
	}

	if len(file.Packages) == 0 {
		say.Printf(deps.stdout, "No packages in rtly.lock: nothing to vendor.\n")

		return pruneVendor(deps, nil)
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	client.WarmKeys(ctx, fetch.LockSpecs(file.Packages))

	for _, pkg := range file.Packages {
		err = client.Vendor(ctx, ".", &pkg)
		if err != nil {
			return offerOffline(deps, cmdVendor, "", file.Packages,
				entryError(pkg.Name, pkg.Version, err))
		}
	}

	err = client.VendorCheckpoint(ctx, ".", file.Packages)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	deps.put("vendored", len(file.Packages))
	say.Printf(
		deps.stdout,
		"Vendored %s into %s.\n",
		packageCount(len(file.Packages)),
		fetch.VendorPath,
	)

	return pruneVendor(deps, file.Packages)
}

func pruneVendor(deps env, rows []lock.Package) error {
	gone, err := fetch.PruneVendor(".", rows)
	deps.put("removed", gone)

	if gone > 0 {
		say.Printf(
			deps.stdout,
			"Removed from %s what rtly.lock no longer names: %d.\n",
			fetch.VendorPath,
			gone,
		)
	}

	return err //nolint:wrapcheck // worded by fetch
}

func restoreOffline(ctx context.Context, deps env, file lock.File) error {
	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	client.Offline = true
	client.Warnings = deps.stdout
	restored := 0

	for _, pkg := range file.Packages {
		owner, name := lock.SplitName(pkg.Name)

		err = pkgdir.Unlink(".", owner, name, pkg.Version)
		if err != nil {
			return err //nolint:wrapcheck // worded by pkgdir
		}

		_, statErr := os.Stat(filepath.Join(".rtly", "pkgs", owner, name, pkg.Version))
		if statErr == nil {
			continue
		}

		err = client.Restore(ctx, ".", &pkg)
		if err != nil {
			return entryError(pkg.Name, pkg.Version, err)
		}

		restored++
	}

	deps.put(fetchedKey, restored)

	say.Printf(
		deps.stdout,
		"Offline: %d installed from the cache, %d already installed. "+
			"Files were not checked against the log. Run rtly verify when the hub is reachable.\n",
		restored,
		len(file.Packages)-restored,
	)

	_, err = staleUnlessLocked(ctx, deps)

	return err
}

type lockedKey struct{}

// staleUnlessLocked says nothing under --locked, which fails with the same lines.
func staleUnlessLocked(ctx context.Context, deps env) (bool, error) {
	if ctx.Value(lockedKey{}) != nil {
		deps.stdout = io.Discard
	}

	return warnStale(deps)
}

func fetchMissing(
	ctx context.Context,
	deps env,
	client *fetch.Client,
	file lock.File,
) (int, error) {
	fetched := 0

	for _, pkg := range file.Packages {
		owner, name := lock.SplitName(pkg.Name)

		err := pkgdir.Unlink(".", owner, name, pkg.Version)
		if err != nil {
			return fetched, err //nolint:wrapcheck // worded by pkgdir
		}

		_, statErr := os.Stat(filepath.Join(".rtly", "pkgs", owner, name, pkg.Version))
		if statErr == nil {
			changed, dropErr := dropChanged(ctx, deps, ".", &pkg)
			if dropErr != nil {
				return fetched, dropErr
			}

			if !changed && !fetch.MissingDeps(".", file, &pkg) {
				err = client.RefuseDisputed(ctx, ".", pkg.Name, pkg.Version)
				if err != nil {
					return fetched, err //nolint:wrapcheck // worded by fetch
				}

				continue
			}
		}

		err = fetchRow(ctx, deps, client, file, &pkg, statErr)
		if err != nil {
			return fetched, err
		}

		fetched++
	}

	deps.put(fetchedKey, fetched)

	return fetched, nil
}

func fetchRow(
	ctx context.Context,
	deps env,
	client *fetch.Client,
	file lock.File,
	row *lock.Package,
	statErr error,
) error {
	version := row.Version
	if statErr != nil {
		version = rightVersion(ctx, client, file, row)
	}

	err := addTo(ctx, deps, client, row.Name+"@"+version)
	if err != nil {
		return entryError(row.Name, version, err)
	}

	if ctx.Value(lockedKey{}) != nil {
		return nil
	}

	now, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	sayNewVersion(deps, row, now)

	return nil
}

const fetchedKey = "fetched"

func fetchCmd(ctx context.Context, deps env, args []string) error {
	locked := slices.ContainsFunc(args, isLockedFlag)

	err := strayArgs(cmdFetch, slices.DeleteFunc(slices.Clone(args), isLockedFlag))
	if err != nil {
		return err
	}

	err = needLockToFetch(deps)

	if nothing, found := errors.AsType[nothingError](err); found {
		say.Printf(deps.stdout, "%s\n", nothing.Error())
		deps.put(fetchedKey, 0)

		return nil
	}

	if err != nil {
		_, noConfig := os.Stat(config.FileName)
		if noConfig == nil {
			linkToolchain(ctx, deps, []string{cmdFetch})
		}

		return err
	}

	file, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	if len(file.Packages) == 0 {
		say.Printf(deps.stdout, "No packages in rtly.lock: nothing to fetch.\n")
		deps.put(fetchedKey, 0)

		_, err = warnStale(deps)

		return err
	}

	if locked {
		ctx = context.WithValue(ctx, lockedKey{}, true)
	}

	run := func() error { return fetchOnline(ctx, deps, file) }
	if agent.Offline() {
		run = func() error { return restoreOffline(ctx, deps, file) }
	}

	if locked {
		err = lockedFetch(deps.stdout, run)
	} else {
		err = run()
	}

	warnRowsAfterFetch(ctx, deps, err)

	return err
}

// A check that failed has already named the row, and a silent network is not asked again.
func warnRowsAfterFetch(ctx context.Context, deps env, err error) {
	if !errors.Is(err, fetch.ErrVerify) && !errors.Is(err, fetch.ErrNotInstalled) &&
		!errors.Is(err, fetch.ErrNetwork) {
		warnOffLog(ctx, deps)
	}
}

func fetchOnline(ctx context.Context, deps env, file lock.File) error {
	err := fetchAll(ctx, deps, file)

	return offerOffline(deps, cmdFetch, ".", file.Packages, err)
}

// offerOffline adds the way on to an error, so that it is read after what went wrong.
func offerOffline(deps env, name, installed string, pkgs []lock.Package, err error) error {
	if !errors.Is(err, fetch.ErrNetwork) {
		return err
	}

	client, clientErr := newFetch(deps)
	if clientErr != nil || client.Offline || !client.Cached(installed, pkgs) {
		return err
	}

	return reworded{
		error: err,
		text: err.Error() + "\nEvery locked package is cached: rtly " + name +
			" --offline works without the hub.",
	}
}

func isLockedFlag(arg string) bool { return arg == flagLocked || arg == flagFrozen }

func fetchAll(ctx context.Context, deps env, file lock.File) error {
	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	client.Reuse = true
	client.WarmArchives(ctx, ".", fetch.LockSpecs(file.Packages))

	fetched, err := fetchMissing(ctx, deps, client, file)
	if err != nil {
		return err
	}

	if fetched == 0 {
		err = verify.AllWith(ctx, client, ".")
		// A fetch installs: a dispute it could not ask about is warned of, not a failure.
		if err != nil && !errors.Is(err, verify.ErrUnchecked) {
			return err //nolint:wrapcheck // worded by the verify package
		}
	}

	stale, err := staleUnlessLocked(ctx, deps)
	if err != nil {
		return err
	}

	if fetched == 0 && !stale {
		say.Printf(deps.stdout, "Up to date: %s installed.\n", packageCount(len(file.Packages)))
	}

	return nil
}

func needLock() error {
	where := missingLock()
	if where == "" {
		return nil
	}

	return fetch.Fail( //nolint:wrapcheck // worded by fetch
		fetch.ErrUsage, "no rtly.lock in "+where,
	)
}

// noPackagesYet is the calm answer in a project that has no packages, or empty elsewhere.
func noPackagesYet(verb string) string {
	dir, found := strings.CutSuffix(missingLock(), ": "+noLockHint)

	_, err := os.Stat(moduleFile)
	if !found || err != nil {
		return ""
	}

	return "no rtly.lock in " + dir + ", so there is nothing to " + verb +
		". rtly add <github.com/owner/name> brings a package in"
}

func needLockTo(verb string) error {
	said := noPackagesYet(verb)
	if said == "" {
		return needLock()
	}

	return fetch.Fail(fetch.ErrUsage, said) //nolint:wrapcheck // worded by fetch
}

// needLockToFetch tells whoever cloned a Bazel project without rtly.lock how to build it.
func needLockToFetch(deps env) error {
	where := missingLock()

	dir, found := strings.CutSuffix(where, ": "+noLockHint)
	if !found {
		return needLockTo(cmdFetch)
	}

	project, err := projectFolder()
	if err != nil {
		return needLock()
	}

	//nolint:gosec // the project
	module, err := os.ReadFile(filepath.Join(project, moduleFile))
	if err != nil {
		return needLock()
	}

	packages := false

	bazel.EachDep(string(module), func(string, string) { packages = true })

	step, rattle := claims.BuildSteps(project)
	if !rattle && !packages {
		return needLockTo(cmdFetch)
	}

	if !packages && !strings.HasSuffix(step, flagBazelrc+" user.bazelrc") {
		return nothingError(buildHow(deps))
	}

	said := "no rtly.lock in " + dir + ", so there is nothing to fetch."
	if packages {
		said = "no rtly.lock in " + dir + ". MODULE.bazel names Rattlery packages that nothing " +
			"locks, so rtly cannot verify them: the owner can commit rtly.lock. " +
			"Bazel downloads them itself." + registryAdvice(deps, project)
	}

	return fetch.Fail( //nolint:wrapcheck // worded by fetch
		fetch.ErrUsage, said+cloneBuild(deps, step)+
			"\nTo use a package from the hub, run rtly add",
	)
}

// nothingFetched is rtly fetch where no rtly.lock is: it wrote nothing, so it changes nothing.
func nothingFetched(args []string) bool {
	_, err := os.Stat(lock.FileName)

	return args[0] == cmdFetch && errors.Is(err, fs.ErrNotExist)
}

// nothingError is the answer in a Bazel project that has no packages to install.
type nothingError string

func (n nothingError) Error() string { return string(n) }

func buildHow(deps env) string {
	said := "Nothing to fetch: there is no rtly.lock here. "
	if !deps.canPublish {
		return said + needsLinux + " rtly add brings a package in."
	}

	return said + "To build: rtly build (a library: rtly test). rtly add brings a package in."
}

// registryAdvice is the .bazelrc lines without which Bazel cannot find the packages.
func registryAdvice(deps env, project string) string {
	if !deps.canPublish {
		return ""
	}

	//nolint:errcheck,gosec // no .bazelrc holds no line
	rc, _ := os.ReadFile(filepath.Join(project, ".bazelrc"))
	if strings.Contains(string(rc), bazel.RegistryURL(hub.BaseURL())) {
		return ""
	}

	return "\nAdd to .bazelrc, so bazel finds them:\n  " +
		strings.Join(bazel.RegistryLines(), "\n  ")
}

// cloneBuild is the commands that build the cloned project, each on a line of its own.
func cloneBuild(deps env, step string) string {
	if !deps.canPublish {
		return "\n" + needsLinux
	}

	said := "\nTo build a project you cloned, run:\n"
	if step != "" {
		said += "  " + step + "\n"
	}

	said += "  rtly build"
	if strings.HasSuffix(step, flagBazelrc+" user.bazelrc") {
		said += "\nThe first command writes lines marked # rtly to user.bazelrc, leaves " +
			"MODULE.bazel as it is and prints the line .bazelrc needs: add it before building."
	}

	return said
}

// missingLock is the folder without rtly.lock and what to run there, or "" when it is there.
func missingLock() string {
	_, statErr := os.Stat(lock.Path("."))
	if !errors.Is(statErr, os.ErrNotExist) {
		return ""
	}

	dir, absErr := filepath.Abs(".")
	if absErr != nil {
		dir = "."
	}

	hint := noLockHint

	cfg, cfgErr := config.Load(".")
	if cfgErr == nil && len(cfg.Dependencies) > 0 {
		hint = "run rtly lock"
	}

	return dir + ": " + hint
}

func readLock() (lock.File, error) {
	err := needLock()
	if err != nil {
		return lock.File{Packages: nil}, err
	}

	file, err := lock.Read(".")
	if err != nil {
		return file, fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	return file, nil
}

func verifyCmd(ctx context.Context, deps env, _ []string) error {
	err := needLockTo(cmdVerify)
	if err != nil {
		return err
	}

	file, err := lock.Read(".")
	if err != nil {
		return fetch.LockProblem(err) //nolint:wrapcheck // worded by fetch
	}

	deps.put("verified", 0)

	warnUnlocked(deps.stdout, file)

	if len(file.Packages) == 0 {
		say.Printf(deps.stdout, "No packages in rtly.lock: nothing to verify.\n")

		return nil
	}

	err = verify.All(ctx, deps.client.Base, ".", deps.stdout)

	if partial, ok := errors.AsType[*verify.PartialError](err); ok {
		deps.put("verified", partial.Checked)
		deps.put("unchecked", partial.Total-partial.Checked)
		say.Printf(
			deps.stdout,
			"The files match rtly.lock for %s, but this is not a full verify, so it fails (exit 4):\n",
			packageCount(partial.Total),
		)
	} else {
		sayNotAsked(cmdVerify, deps.errlog.Writer())
	}

	if err != nil {
		return err //nolint:wrapcheck // worded by the verify package
	}

	deps.put("verified", len(file.Packages))
	say.Printf(deps.stdout, "Verified %s.\n", packageCount(len(file.Packages)))

	return nil
}

type publishOpts struct {
	bundle  *bundleOpts
	confirm string
	dir     string
	yes     bool
	inCI    bool
	dryRun  bool
}

type bundleOpts struct {
	archivePath, claimsPath, signaturePath, publicKeyPath, folder string
}

const publishUsage = "Usage: rtly publish [--yes] [--confirm name@version] [--dry-run] [--json] [dir] | " +
	"rtly publish --all [--yes] [--confirm name@version,...] [--dry-run] [--json] [dir] | " +
	"rtly publish --archive <file> [--claims <file>] [--signature <file>] [--public-key <file>] " +
	"[--folder <dir>]"

func parsePublish(args []string) (publishOpts, bool) {
	opts := publishOpts{bundle: nil, confirm: "", dir: ".", yes: false, inCI: false, dryRun: false}
	seenDir := false

	var bundle bundleOpts

	rest, ok := valueFlags(args, map[string]*string{
		flagConfirm: &opts.confirm, flagFolder: &bundle.folder,
		flagArchive: &bundle.archivePath, flagClaims: &bundle.claimsPath,
		flagSignature: &bundle.signaturePath, flagPublicKey: &bundle.publicKeyPath,
	})
	if !ok {
		return opts, false
	}

	for _, arg := range rest {
		switch {
		case arg == flagYes || arg == "-y":
			opts.yes = true
		case arg == flagDryRun:
			opts.dryRun = true
		case seenDir || strings.HasPrefix(arg, "-"):
			return opts, false
		default:
			opts.dir, seenDir = arg, true
		}
	}

	return withBundle(opts, &bundle, seenDir)
}

func withBundle(opts publishOpts, bundle *bundleOpts, seenDir bool) (publishOpts, bool) {
	if bundle.archivePath == "" {
		return opts, *bundle == bundleOpts{
			archivePath: "", claimsPath: "", signaturePath: "", publicKeyPath: "", folder: "",
		}
	}

	opts.bundle = bundle

	return opts, !seenDir
}

func confirm(stdin io.Reader, out io.Writer, packed *pack.Result, claimed string) error {
	for _, file := range packed.Files {
		say.Printf(out, "%10d  %s\n", file.Size, file.Path)
	}

	say.Printf(out, "Description: %s\n", packed.Description)
	sayDeps(out, packed.Deps)

	if claimed != "" {
		say.Printf(out, "%s\n", claimed)
	}

	question := fmt.Sprintf(
		"Publish %s %s with these %d files", packed.Name, packed.Version, len(packed.Files))
	if _, yes := askPublish(stdin, out, question); !yes {
		return errAborted
	}

	return nil
}

// saidYes takes a yes from a whole line, or from one that the end of the input cut off.
func saidYes(answer string, err error) bool {
	return (err == nil || errors.Is(err, io.EOF)) &&
		strings.ToLower(strings.TrimSpace(answer)) == "y"
}

func readLine(stdin io.Reader) (string, error) {
	if left := takeUnread(stdin); left != nil {
		said := <-left

		return said.line, said.err
	}

	return scanLine(stdin)
}

func scanLine(stdin io.Reader) (string, error) {
	const mostEmpty = 100

	var line []byte

	for next, empty := make([]byte, 1), 0; empty < mostEmpty; {
		got, err := stdin.Read(next)
		line = append(line, next[:got]...)

		if err != nil || got > 0 && next[0] == '\n' {
			return string(line), err
		}

		empty++
		if got > 0 {
			empty = 0
		}
	}

	return string(line), io.ErrNoProgress
}

func gatherThenCompare(
	ctx context.Context, deps env, opts *publishOpts, packed *pack.Result,
) (claims.Report, error) {
	got, err := gatherToPublish(ctx, deps, opts.dir)
	if err != nil {
		return got, err
	}

	return got, sayChanged(deps, opts, packed)
}

// sayChanged warns of sources edited while the proof build ran, and asks again where a person answers.
func sayChanged(deps env, opts *publishOpts, packed *pack.Result) error {
	const named = 3

	changed := packed.Changed(opts.dir)
	if len(changed) == 0 {
		return nil
	}

	names := strings.Join(changed[:min(named, len(changed))], ", ")
	if len(changed) > named {
		names += fmt.Sprintf(" and %d more", len(changed)-named)
	}

	warn(deps, []string{"the files changed after they were packed: " + names + ". This upload " +
		"holds them as they were before, so run rtly publish again to pack them as they are now"})

	if opts.yes || opts.inCI {
		return nil
	}

	said, yes := askPublish(deps.stdin, deps.stdout, "Publish the files as they were packed")

	// The publish already has its yes, so input that ends here does not stop it.
	if yes || said.line == "" && errors.Is(said.err, io.EOF) {
		return nil
	}

	return errAborted
}

func hostCanPublish(ctx context.Context) bool {
	host := thisMachine(ctx)

	return host.goos == "linux" && host.goarch == "amd64"
}

func warnReady(
	ctx context.Context,
	deps env,
	listing *pack.Listing,
	files []pack.File,
	ready *claims.Readiness,
) {
	dir := listing.Dir

	warn(deps, listing.Notes())
	warn(deps, pack.HomePaths(dir, files))
	warn(deps, bundleWarnings(dir, files))
	// A blocker for rtly's own line says what the note would.
	if !slices.ContainsFunc(ready.Blockers, claims.OwnLineGone) {
		warn(deps, overrideNotes(dir))
	}

	warn(deps, ready.Warnings)
	warn(deps, waysOn(ctx, deps, dir, ready.Warnings))
	warn(deps, depWarnings(ctx, listing))
	warn(deps, leftOutWarnings(dir))
	warn(deps, initman.OldTagCheck(dir))
}

func confirmedIfPacked(confirmed string, packed *pack.Result) error {
	if packed.Name == "" {
		return nil
	}

	return checkConfirmed(confirmed, packed.Name, packed.Version)
}

func prepare(ctx context.Context, deps env, opts *publishOpts) (pack.Result, error) {
	var blockers blockedError
	if !deps.canPublish {
		blockers = append(blockers, platformBlocker(ctx, deps, opts.dir))
	}

	var unstated []error

	fetchDepsAlone(ctx, deps, cmdPublish, opts.dir)

	err := stateAndWarn(ctx, deps, opts.dir)
	if err != nil {
		return pack.Result{}, err
	}

	listing := pack.NewListing(opts.dir)

	packed, err := listing.Pack()
	if errors.Is(err, pack.ErrNoManifest) {
		// Listed last: rtly init needs what the other lines ask for.
		unstated = []error{fmt.Errorf("%w (looked in %s): run rtly init", err, opts.dir)}
	} else if err != nil {
		blockers = append(blockers, fmt.Errorf("%w (looked in %s)", err, opts.dir))
	}

	asReleased(ctx, deps, opts.dir, &packed)

	wrong := checkPacked(ctx, deps, opts, &packed)
	if wrong != nil {
		return packed, wrong
	}

	warn(deps, append(offGitLab(packed.Name), packed.Warnings...))

	ready := claims.CheckListed(listing)
	warnReady(ctx, deps, listing, packed.Files, &ready)

	// What this machine's toolchain lacks does not matter where it cannot publish at all.
	if !deps.canPublish {
		ready.Blockers = slices.DeleteFunc(ready.Blockers, noToolchain)
	}

	blockers = append(blockers, ready.Blockers...)
	if deps.canPublish {
		blockers = append(blockers, programBlockers(listing)...)
	}

	blockers = moduleFirst(append(blockers, unstated...))
	// A toolchain that can be fetched waits until the publish is confirmed.
	if len(blockers) > 0 && !canFetch(ctx, deps, opts.dir, blockers) {
		return packed, blockers
	}

	err = confirmUnsure(deps, opts, &packed)

	return packed, err
}

// confirmUnsure asks before an upload that nothing has said yes to.
func confirmUnsure(deps env, opts *publishOpts, packed *pack.Result) error {
	if opts.yes || opts.inCI {
		return nil
	}

	return confirm(deps.stdin, deps.stdout, packed, claimCount(opts.dir))
}

func publishCmd(ctx context.Context, deps env, args []string) error {
	if slices.Contains(args, flagAll) {
		return publishAll(ctx, deps, args)
	}

	opts, ok := parsePublish(args)
	if !ok {
		return usageError(publishUsage)
	}

	if opts.confirm == "" && slices.Contains(args, flagConfirm) {
		warn(deps, []string{flagConfirm + " is empty, so the name and version are not compared"})
	}

	run := publishRun{
		ci:      login.InCI(os.Getenv),
		gitlab:  os.Getenv("GITLAB_CI") == "true",
		archive: opts.bundle != nil,
		signed:  opts.bundle != nil && opts.bundle.signaturePath != "",

		elsewhere: !deps.canPublish,
	}

	ctx, siblings := withSiblings(ctx)

	err := runPublish(ctx, deps, &opts)

	_, sent := errors.AsType[*receiptError](err)
	if opts.dryRun || err != nil && !sent {
		siblings.restore(deps, nil)
	}

	return withFix(err, run)
}

func runPublish(ctx context.Context, deps env, opts *publishOpts) error {
	if shownOf(ctx) == "" {
		sayPackageOverrides(say.Safe(deps.errlog.Writer()), opts.dir)
	}

	if opts.dryRun {
		return dryRun(ctx, deps, opts)
	}

	opts.inCI = login.InCI(os.Getenv)

	if opts.bundle != nil {
		return publishArchive(ctx, deps, opts)
	}

	hubWarnings, err := publishProject(ctx, deps, opts)
	sayFork(deps, opts.dir, hubWarnings)

	return err
}

// publishProject returns the hub's warnings, so that none of them is said twice.
func publishProject(ctx context.Context, deps env, opts *publishOpts) ([]string, error) {
	before := deps
	// publish --all has said the warnings with its question.
	if shownOf(ctx) != "" {
		before.stdout = io.Discard
	}

	packed, err := prepare(ctx, before, opts)
	if err != nil {
		return nil, err
	}

	err = fetchToolchain(ctx, deps, opts.dir, lacksToolchain(opts.dir), 0, func(line string) {
		say.Printf(deps.stdout, "%s\n", line)
	})
	if err != nil {
		return nil, err
	}

	if ready := claims.Check(opts.dir); deps.canPublish && len(ready.Blockers) > 0 {
		return nil, blockedError(ready.Blockers)
	}

	runner := runnerFor(ctx, deps)

	if !opts.inCI {
		_, err = signIn(ctx, runner)
		if err != nil {
			return nil, err
		}
	}

	got, err := gatherThenCompare(ctx, deps, opts, &packed)
	if err != nil {
		return nil, err
	}

	sayListed(deps, &got)
	warn(deps, unsaidWarnings(opts.dir, &got))
	warn(deps, testsWarnings(&got))
	sayProvedParts(deps, got.Claims)
	warn(deps, claims.WeakClaims(opts.dir, got.Claims))

	rel := release{
		runner:      runner,
		name:        packed.Name,
		version:     packed.Version,
		signature:   "",
		archive:     packed.Archive,
		claims:      got.Claims,
		signLocally: true,
		inCI:        opts.inCI,
		checked:     false,
		limit:       limitOf(got.Warnings).and(testsWarnings(&got)), hubWarnings: nil,
		folder:    publishFolder(ctx, opts, packed.Name),
		confirmed: opts.confirm,
	}

	err = upload(ctx, deps, &rel)

	return rel.hubWarnings, err
}

func sayFork(deps env, dir string, hubWarnings []string) {
	said := slices.ContainsFunc(hubWarnings, func(warning string) bool {
		return strings.Contains(warning, "rattle-foundation compiler")
	})
	if !said && claims.ForFork(dir) {
		deps.errlog.Println("Warning: written for the rattle-foundation compiler. " +
			"Our re-check uses Anthropic's compiler and may not be able to check it.")
	}
}

func loadRelease(bundle *bundleOpts, inCI bool) (release, error) {
	inputs, err := readSignInputs(bundle.archivePath, bundle.claimsPath)
	if err != nil {
		return release{}, err
	}

	rel := release{
		runner: nil,
		name:   inputs.info.Name, version: inputs.info.Version, signature: "",
		archive: inputs.data, claims: inputs.claims, signLocally: false, inCI: inCI, checked: false,
		limit: nil, hubWarnings: nil, folder: "", confirmed: "",
	}

	if bundle.signaturePath == "" {
		return rel, nil
	}

	text, err := readFile(bundle.signaturePath, maxSmallFile)
	if err != nil {
		return release{}, err
	}

	rel.signature = strings.TrimSpace(string(text))
	if rel.signature == "" {
		return release{}, usageError(bundle.signaturePath + " is empty")
	}

	rel.checked, err = checkSignature(bundle.publicKeyPath, &rel, inputs.info.Sum)

	return rel, err
}

func publishArchive(ctx context.Context, deps env, opts *publishOpts) error {
	rel, err := loadRelease(opts.bundle, opts.inCI)
	if err != nil {
		return err
	}

	rel.confirmed = opts.confirm

	if opts.bundle.folder != "" {
		rel.folder = archiveFolder(ctx, deps, opts, rel.name)
	}

	if rel.signature != "" && !rel.checked {
		say.Printf(deps.stdout, "The signature was not checked locally: the hub will check it.\n")
	}

	if warning := claims.ClaimsWarning(rel.claims); warning != "" {
		warn(deps, []string{
			warning + ". Claims packed by an older rtly tell them apart after " +
				"rtly self update and a new rtly pack",
		})
	}

	_, private, err := archiveFiles(rel.archive)
	if err != nil {
		return err
	}

	warn(deps, private)
	sayProvedParts(deps, rel.claims)
	say.Printf(
		deps.stdout,
		"Publishing %s %s from %s\n",
		rel.name,
		rel.version,
		opts.bundle.archivePath,
	)

	return upload(ctx, deps, &rel)
}

// archiveFolder is what a publish from the --folder directory would send as its folder.
func archiveFolder(ctx context.Context, deps env, opts *publishOpts, name string) string {
	from := *opts
	from.dir = opts.bundle.folder

	_, err := pack.Git(ctx, from.dir, "rev-parse", "--show-prefix")
	if err != nil {
		why := " is not in a git repository"

		_, missing := os.Stat(from.dir)
		if errors.Is(missing, fs.ErrNotExist) {
			why = " is not there"
		}

		warn(deps, []string{from.dir + why + ", so this is published without a folder"})

		return ""
	}

	return publishFolder(ctx, &from, name)
}

func sayProvedParts(deps env, raw []byte) {
	if line := claims.ProvedParts(raw); line != "" {
		say.Printf(deps.stdout, "%s\n", line)
	}

	if note := claims.CutNote(raw); note != "" {
		say.Printf(deps.stdout, "%s\n", note)
	}
}

// The folder, --json and --report.
const claimsArgs = 3

// claims needs no hub with a toolchain in place, so a busy one holds it only this long.
const claimsPatience = 15 * time.Second

func claimsCmd(ctx context.Context, deps env, args []string) error {
	rest, asJSON := takeJSON(args)
	rest, report := dropWord(rest, flagReport, cmdClaims, cmdClaims)

	dir, err := claimsFolder(rest, report)
	if err != nil {
		return err
	}

	done, err := claimsStop(deps, claimsTarget{dir: dir, asJSON: asJSON})
	if done {
		return err
	}

	sayOverrideState(say.Safe(deps.errlog.Writer()), dir)

	if !deps.canPublish {
		return reworded{
			error: errUnsupported,
			text: "claims come from a proof build, which needs x86-64 Linux: run rtly claims " +
				inWSL(ctx) + "on Linux. rtly init --ci is for publishing",
		}
	}

	out := deps.stdout
	if asJSON {
		out = deps.errlog.Writer()
	}

	sayClaiming(out, dir)

	err = fetchToolchain(ctx, deps, dir, lacksToolchain(dir), claimsPatience, func(line string) {
		if asJSON {
			deps.errlog.Println(line)
		} else {
			say.Printf(deps.stdout, "%s\n", line)
		}
	})
	if err != nil {
		return err
	}

	got, err := claimsOf(ctx, deps, claimsTarget{dir: dir, asJSON: asJSON}, report)
	if err != nil {
		return err
	}

	sayClaimWarnings(deps, dir, &got)

	if asJSON {
		printClaimsJSON(deps, &got)
	} else {
		printClaimsSummary(deps, &got)
	}

	return nil
}

func sayListed(deps env, got *claims.Report) {
	for _, line := range got.Libraries {
		say.Printf(deps.stdout, "%s\n", line)
	}
}

func testsWarnings(got *claims.Report) []string {
	if len(got.TestsFailed) == 0 {
		return nil
	}

	return []string{"Every proof passed. " + claims.TestsNote(got.TestsFailed) +
		". Publishing goes on. The package page will show them as unevaluated if they fail there too"}
}

// unsaidWarnings leaves out those of a Bazel project, which the checks before the build said.
func unsaidWarnings(dir string, got *claims.Report) []string {
	if claims.IsBazel(dir) {
		return nil
	}

	return got.Warnings
}

func sayClaiming(out io.Writer, dir string) {
	if claims.IsBazel(dir) {
		say.Printf(out, "Building and proving without your bazelrc files, "+
			"which can take about 10 minutes the first time.\n")
	}
}

type claimsTarget struct {
	dir    string
	asJSON bool
}

// claimsStop says whether claims ends before any download, and with what.
func claimsStop(deps env, target claimsTarget) (bool, error) {
	err := brokenManifest(target.dir)
	if err != nil {
		return true, err
	}

	if !emptyFolder(target.dir) {
		return false, nil
	}

	if target.asJSON {
		deps.errlog.Println(noProject(target.dir))

		return false, nil
	}

	say.Printf(deps.stdout, "%s\n", noProject(target.dir))

	return true, nil
}

func sayClaimWarnings(deps env, dir string, got *claims.Report) {
	if warning := claims.Unclaimed(dir); warning != "" {
		deps.errlog.Println("Warning: " + warning + ".")
	}

	for _, warning := range slices.Concat(got.Warnings, testsWarnings(got)) {
		deps.errlog.Println("Warning: " + warning + ".")
	}
}

// printClaimsJSON keeps stdout to the claims JSON alone.
func printClaimsJSON(deps env, got *claims.Report) {
	summarise(deps.errlog.Println, got)
	say.Printf(deps.stdout, "%s\n", got.Claims)
}

func printClaimsSummary(deps env, got *claims.Report) {
	summarise(func(line ...any) { say.Printf(deps.stdout, "%s\n", line...) }, got)

	if line := claims.Total(got.Claims); line != "" {
		say.Printf(deps.stdout, "%s. rtly claims --json prints each one.\n", line)
	}
}

func summarise(out func(...any), got *claims.Report) {
	for _, line := range got.Libraries {
		out(line)
	}

	if line := claims.ProvedParts(got.Claims); line != "" {
		out(line)
	}

	if note := claims.CutNote(got.Claims); note != "" {
		out(note)
	}
}

type release struct {
	runner                   *login.Login
	limit                    *hubLimit
	name, version, signature string
	folder, confirmed        string
	archive, claims          []byte
	hubWarnings              []string
	signLocally, inCI        bool
	checked                  bool
}

// A laptop's folder says where the user keeps things, unless the repository is the package's own.
func publishFolder(ctx context.Context, opts *publishOpts, name string) string {
	repository := initman.Repository(ctx, opts.dir)
	if !opts.inCI && !strings.EqualFold(repository, lock.Moved(name)) {
		return ""
	}

	return repoFolder(ctx, opts.dir)
}

// repoFolder is where dir sits below the top of its git repository, empty at the top or without git.
func repoFolder(ctx context.Context, dir string) string {
	out, err := pack.Git(ctx, dir, "rev-parse", "--show-prefix")
	if err != nil {
		return ""
	}

	return strings.TrimSuffix(strings.TrimRight(string(out), "\r\n"), "/")
}

func signatureOf(rel *release) (string, error) {
	if !rel.signLocally {
		return rel.signature, nil
	}

	return signUpload(rel.name, rel.version, rel.archive, rel.claims)
}

func checkConfirmed(confirmed, name, version string) error {
	got := name + "@" + version
	if confirmed == "" || confirmed == got {
		return nil
	}

	return refuse(
		"nothing was uploaded: this would publish " + got + ", not the confirmed " + confirmed,
	)
}

func upload(ctx context.Context, deps env, rel *release) error {
	err := checkConfirmed(rel.confirmed, rel.name, rel.version)
	if err != nil {
		return err
	}

	runner := rel.runner
	if runner == nil {
		runner = newLogin(deps.client, deps.stdout)
	}

	token, err := signIn(ctx, runner)
	if err != nil {
		return err
	}

	signature, err := signatureOf(rel)
	if err != nil {
		return err
	}

	weaker := weakerThanEarlier(ctx, deps, rel.name, rel.version)

	warn(deps, weaker(rel.claims, inArchive(rel.archive)))

	rel.annotate(deps)

	sayFolder(deps, rel.folder)

	res, err := deps.client.Publish(ctx, token, rel.archive, rel.claims, signature, rel.folder)
	if err != nil {
		return publishFailed(ctx, deps, rel, err)
	}

	res.Name = lock.Moved(res.Name)

	deps.put("name", res.Name)
	deps.put("version", res.Version)
	deps.put("sha256", res.SHA256)
	deps.put("log_index", res.Index)
	deps.put("url", res.URL)

	if slices.ContainsFunc(res.Warnings, saysUnchanged) {
		return acceptUnchanged(ctx, deps, rel, &res)
	}

	say.Printf(deps.stdout, "Published %s %s\nsha256 %s\nlog entry %d\n",
		res.Name, res.Version, res.SHA256, res.Index)
	queued := sayCheckRun(deps, sayQueued(ctx, deps, res.Name), res.CheckRunBy)
	say.Printf(deps.stdout, "To withdraw a bad release: rtly yank %s@%s\n", res.Name, res.Version)
	logWarnings(deps, res.Warnings)
	sayBadges(ctx, deps, rel, res.Name)

	if rel.inCI {
		writeJobSummary(deps, os.Getenv("GITHUB_STEP_SUMMARY"), res.Name, res.Version, queued,
			rel.claims, rel.limit.with(res.Warnings), summaryPublished)
	}

	rel.hubWarnings = res.Warnings

	return checkReceipt(ctx, deps, rel, &res, checkedLine)
}

// publishFailed lets a publish that the hub already holds pass.
func publishFailed(ctx context.Context, deps env, rel *release, err error) error {
	refused, ok := errors.AsType[*hub.RefusedError](err)
	retried := ok && refused.Code == codeVersionExists && refused.Doubt != nil
	name := lock.Moved(rel.name)

	if alreadyPublished(ctx, deps, name, rel.version, rel.archive, err) {
		if retried {
			sayArrived(ctx, deps, rel)
		} else {
			sayUnchanged(deps, name, rel.version)
		}

		return nil
	}

	if retried {
		err = refused.Doubt
	}

	checkFirst(err, name+"@"+rel.version, "you publish again")

	return ownerSignature(err, name)
}

// sayArrived is for a retried publish whose earlier try the hub took.
func sayArrived(ctx context.Context, deps env, rel *release) {
	digest, _, _ := ownerkey.ArchiveSum(rel.archive) //nolint:errcheck // alreadyPublished read it
	name := lock.Moved(rel.name)

	deps.put("name", name)
	deps.put("version", rel.version)
	deps.put("sha256", digest)
	say.Printf(deps.stdout, "Published %s %s\nsha256 %s\n", name, rel.version, digest)
	page := sayQueued(ctx, deps, name)
	say.Printf(deps.stdout, "To withdraw a bad release: rtly yank %s@%s\n", name, rel.version)
	sayBadges(ctx, deps, rel, name)

	if rel.inCI {
		writeJobSummary(deps, os.Getenv("GITHUB_STEP_SUMMARY"), name, rel.version,
			queuedAt{time.Time{}, page}, rel.claims, rel.limit.with(nil), summaryPublished)
	}
}

func sayUnchanged(deps env, name, version string) {
	deps.put("name", name)
	deps.put("version", version)
	deps.put("already_published", true)
	say.Printf(deps.stdout, "%s %s is already published with this archive: nothing to do.\n",
		name, version)
}

func sayFolder(deps env, folder string) {
	if folder != "" {
		deps.put("folder", folder)
		say.Printf(deps.stdout, "Folder: %s\n", folder)
	}
}

// sayQueued names the package page, or only the queue when the hub does not say where its pages are.
func sayQueued(ctx context.Context, deps env, name string) string {
	site, err := deps.client.Site(ctx)
	if err != nil || site == "" {
		say.Printf(deps.stdout, "Queued for the re-check.\n")

		return ""
	}

	page := site + "/packages/" + name
	deps.put("page", page)
	say.Printf(deps.stdout, "%s\nQueued for the re-check: its state is on that page.\n", page)

	return page
}

type queuedAt struct {
	startsBy time.Time
	page     string
}

func sayCheckRun(deps env, page string, startsBy time.Time) queuedAt {
	if !startsBy.IsZero() {
		deps.put("check_run_by", startsBy)
		say.Printf(deps.stdout, "%s\n", checkRunLine(startsBy))
	}

	return queuedAt{startsBy, page}
}

func checkRunLine(startsBy time.Time) string {
	return "The next check run starts by about " + startsBy.UTC().Format("15:04") + " UTC."
}

func logWarnings(deps env, warnings []string) {
	for _, warning := range warnings {
		deps.errlog.Printf("warning: %s", warning)
	}
}

func linkCmd(ctx context.Context, deps env, args []string) error {
	return linkGitLab(ctx, deps, args, "Linked", deps.client.LinkGitLab)
}

func unlinkCmd(ctx context.Context, deps env, args []string) error {
	return linkGitLab(ctx, deps, args, "Unlinked", deps.client.UnlinkGitLab)
}

type linkFunc func(ctx context.Context, pass, scope, namespace string) error

func linkGitLab(ctx context.Context, deps env, args []string, verb string, act linkFunc) error {
	if args[0] != gitlabName {
		return usageError(
			"only GitLab namespaces can be linked. Usage: rtly link gitlab <namespace> [scope]",
		)
	}

	if login.InCI(os.Getenv) {
		return usageError("linking needs your own login: run it on your laptop, not in CI")
	}

	pass, err := newLogin(deps.client, deps.stdout).Pass(ctx)
	if err != nil {
		return err //nolint:wrapcheck // the login error is already worded for the user
	}

	scope := pass.Login
	if len(args) > linkArgs {
		scope = manifest.Account(args[linkArgs])
	}

	err = act(ctx, pass.Token, scope, args[1])
	if err != nil {
		return lostLink(ctx, deps, err)
	}

	say.Printf(deps.stdout, "%s GitLab namespace %s and scope %s\n", verb, args[1], scope)

	if verb == "Linked" {
		say.Printf(
			deps.stdout,
			"Next: run rtly init --ci in the project, then push a version tag.\n",
		)
	}

	return nil
}

func yankCmd(ctx context.Context, deps env, args []string) error {
	spec, reason, err := takeFlag(args, flagReason)
	if err != nil {
		return err
	}

	if len(spec) != 1 {
		entry, _ := docFor(cmdYank)

		return usageError(missingMessage(entry))
	}

	return change(ctx, deps, spec[0], "Yanked",
		func(ctx context.Context, pass, name, version string) (hub.Published, error) {
			return deps.client.Yank(ctx, pass, name, version, reason)
		})
}

func unyankCmd(ctx context.Context, deps env, args []string) error {
	return change(ctx, deps, args[0], "Unyanked", deps.client.Unyank)
}

type changeFunc func(ctx context.Context, pass, name, version string) (hub.Published, error)

func checkSpec(spec, verb string) error {
	cmd := strings.ToLower(strings.TrimSuffix(verb, "ed"))
	name, version, _ := strings.Cut(spec, "@")

	if version == "" {
		return usageError(fmt.Sprintf("%s needs a version: rtly %s %s@<version>", cmd, cmd, name))
	}

	_, err := fetch.ParseSpec(spec)
	if err != nil {
		return usageError(err.Error())
	}

	return nil
}

func change(ctx context.Context, deps env, spec, verb string, act changeFunc) error {
	specErr := checkSpec(spec, verb)
	if specErr != nil {
		return specErr
	}

	name, version, _ := strings.Cut(spec, "@")
	name = fetch.FromAddress(name)

	pass, err := signIn(ctx, newLogin(deps.client, deps.stdout))
	if err != nil {
		return err
	}

	res, err := act(ctx, pass, name, version)
	if err != nil {
		checkFirst(err, name+"@"+version, "you run it again")

		return notFoundNamed(err, spec)
	}

	say.Printf(deps.stdout, "%s %s %s\nlog entry %d\n", verb, res.Name, res.Version, res.Index)

	return nil
}

func checkFirst(err error, spec, before string) {
	var network *hub.NetworkError
	if errors.As(err, &network) && network.MayHaveArrived {
		network.Msg += ". Check with rtly info " + spec + " before " + before
	}
}

func signIn(ctx context.Context, runner *login.Login) (string, error) {
	pass, err := runner.Pass(ctx)
	if err != nil {
		return "", err //nolint:wrapcheck // the login error is already worded for the user
	}

	return pass.Token, nil
}

func notFoundNamed(err error, spec string) error {
	var refused *hub.RefusedError
	if errors.As(err, &refused) && refused.Status == http.StatusNotFound {
		return &hub.RefusedError{
			Status: refused.Status, Code: refused.Code, Message: hub.NotFound(spec),
		}
	}

	return err
}

func ownerSignature(err error, name string) error {
	var refused *hub.RefusedError
	if !errors.As(err, &refused) || refused.Status != http.StatusForbidden ||
		(refused.Code != codeBadSignature && refused.Code != codeKeyRequired) {
		return err
	}

	return &ownerSigError{cause: refused, name: name}
}

type ownerSigError struct {
	cause *hub.RefusedError
	name  string
}

func (e *ownerSigError) Error() string {
	if e.cause.Code == codeKeyRequired {
		return e.name + " needs your owner signature. Publish from the machine that holds the key, " +
			"or sign there with rtly sign and publish with rtly publish --archive <file> --signature <file>."
	}

	return "the hub refused the owner signature: it did not match a key registered by the owner (" +
		e.cause.Message + "). Check that the signature file was made with that key for this exact " +
		"archive and claims file, and that the key is registered on the hub."
}

func (e *ownerSigError) Unwrap() error { return e.cause }

func takeWitnessKeys(args []string) ([]string, error) {
	const flag = "--witness-key"

	var rest, keys []string

	own := len(ownArgs(args))

	for idx := 0; idx < len(args); idx++ {
		switch {
		case idx >= own:
			rest = append(rest, args[idx])
		case args[idx] == flag && idx+1 < own && idx+1 < len(args):
			keys = append(keys, args[idx+1])
			idx++
		case strings.HasPrefix(args[idx], flag+"="):
			keys = append(keys, strings.TrimPrefix(args[idx], flag+"="))
		default:
			rest = append(rest, args[idx])
		}
	}

	if len(keys) == 0 {
		return rest, nil
	}

	joined := strings.TrimSpace(os.Getenv("RTLY_WITNESS_KEYS") + " " + strings.Join(keys, " "))

	err := os.Setenv("RTLY_WITNESS_KEYS", joined)
	if err != nil {
		return nil, fmt.Errorf("--witness-key: %w", err)
	}

	return rest, nil
}

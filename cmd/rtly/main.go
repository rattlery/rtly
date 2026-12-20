// Command rtly is the Rattlery client.
package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/doctor"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/login"
	"github.com/rattlery/rtly/internal/mcp"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/verify"
)

const (
	publishArgs     = 2
	exitOK          = 0
	exitRefused     = 1
	exitUsage       = 2
	exitVerify      = 3
	exitNetwork     = 4
	exitUnsupported = 5
	usage           = "usage: rtly version | login | publish [--yes] [dir] | " +
		"add <owner/name[@version]> | fetch | verify | doctor | " +
		"yank <owner/name@version> | unyank <owner/name@version>"
)

var (
	errUsage       = errors.New(usage)
	errUnsupported = errors.New("publishing runs on x86-64 Linux only")
	errAborted     = errors.New("nothing was published: answer y to confirm, or pass --yes")
	errOrg         = errors.New(
		"a laptop login publishes only under your own GitHub login: to publish under an org, publish from CI",
	)
)

type env struct {
	stdin  io.Reader
	stdout io.Writer
	client *hub.Client
}

type command struct {
	run      func(ctx context.Context, deps env, args []string) error
	fallback int
	minArgs  int
	maxArgs  int
}

func commands() map[string]command {
	return map[string]command{
		"login":   {run: loginCmd, fallback: exitRefused, minArgs: 0, maxArgs: 0},
		"publish": {run: publishCmd, fallback: exitRefused, minArgs: 0, maxArgs: publishArgs},
		"yank":    {run: yankCmd, fallback: exitRefused, minArgs: 1, maxArgs: 1},
		"unyank":  {run: unyankCmd, fallback: exitRefused, minArgs: 1, maxArgs: 1},
		"add":     {run: addCmd, fallback: exitVerify, minArgs: 1, maxArgs: 1},
		"fetch":   {run: fetchCmd, fallback: exitVerify, minArgs: 0, maxArgs: 0},
		"verify":  {run: verifyCmd, fallback: exitVerify, minArgs: 0, maxArgs: 0},
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)

	stop()
	os.Exit(code)
}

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
	errlog := log.New(stderr, "", 0)

	if len(args) == 0 {
		errlog.Println(usage)

		return exitUsage
	}

	code, handled := builtin(ctx, args, stdout)
	if handled {
		return code
	}

	cmd, ok := commands()[args[0]]
	count := len(args) - 1

	if !ok || count < cmd.minArgs || count > cmd.maxArgs {
		errlog.Println(usage)

		return exitUsage
	}

	err := cmd.run(ctx, env{stdin: stdin, stdout: stdout, client: hub.New()}, args[1:])
	if err != nil {
		errlog.Println("rtly:", err)
	}

	switch args[0] {
	case "add", "fetch", "verify":
		return fetch.ExitCode(err)
	}

	return exitCode(err, cmd.fallback)
}

type adapter struct{}

func (adapter) Add(ctx context.Context, hubURL, dir, spec string) error {
	_, err := fetch.Add(ctx, hubURL, dir, spec)

	return err //nolint:wrapcheck // worded by fetch
}

func (adapter) VerifyAll(ctx context.Context, hubURL, dir string) error {
	return verify.All(ctx, hubURL, dir) //nolint:wrapcheck // worded by verify
}

func (adapter) Doctor(ctx context.Context, w io.Writer) int {
	return doctor.Run(ctx, w, buildVersion(), hub.New().Base)
}

func builtin(ctx context.Context, args []string, stdout io.Writer) (int, bool) {
	switch {
	case args[0] == "version" && len(args) == 1:
		log.New(stdout, "", 0).Println("rtly", buildVersion())

		return exitOK, true
	case args[0] == "doctor" && len(args) == 1:
		return doctor.Run(ctx, stdout, buildVersion(), hub.New().Base), true
	case args[0] == "mcp" && len(args) == 1:
		return mcp.Command(ctx, buildVersion(), adapter{}), true
	}

	return 0, false
}

func exitCode(err error, fallback int) int {
	var refused *hub.RefusedError

	var netErr net.Error

	var netFail *hub.NetworkError

	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, errUnsupported), errors.Is(err, claims.ErrNoAntt):
		return exitUnsupported
	case errors.Is(err, errAborted), errors.Is(err, errUsage):
		return exitUsage
	case errors.As(err, &netFail), errors.As(err, &netErr):
		return exitNetwork
	case errors.As(err, &refused), refusedLocally(err):
		return exitRefused
	default:
		return fallback
	}
}

func refusedLocally(err error) bool {
	for _, target := range []error{
		pack.ErrNoManifest, pack.ErrTooBig, pack.ErrUnsafe, claims.ErrBad,
		login.ErrDenied, login.ErrOIDCPermission, errOrg,
	} {
		if errors.Is(err, target) {
			return true
		}
	}

	return false
}

func newLogin(client *hub.Client, out io.Writer) *login.Login {
	return login.New(client, new(http.Client), os.Getenv, out)
}

func loginCmd(ctx context.Context, deps env, _ []string) error {
	_, err := newLogin(deps.client, deps.stdout).Pass(ctx)
	if err != nil {
		return err //nolint:wrapcheck // the login error is already worded for the user
	}

	say.Printf(
		deps.stdout,
		"Login works. The pass lives only while a command runs, so publish logs in again.\n",
	)

	return nil
}

func addCmd(ctx context.Context, deps env, args []string) error {
	return addTo(ctx, deps, args[0])
}

func addTo(ctx context.Context, deps env, spec string) error {
	res, err := fetch.Add(ctx, deps.client.Base, ".", spec)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	say.Printf(deps.stdout, "Added %s\n", res)

	return nil
}

func fetchCmd(ctx context.Context, deps env, _ []string) error {
	file, err := lock.Read(".")
	if err != nil {
		return err //nolint:wrapcheck // worded by lock
	}

	for _, pkg := range file.Packages {
		owner, name, _ := strings.Cut(pkg.Name, "/")

		_, statErr := os.Stat(filepath.Join(".rtly", "pkgs", owner, name, pkg.Version))
		if statErr == nil {
			continue
		}

		err = addTo(ctx, deps, pkg.Name+"@"+pkg.Version)
		if err != nil {
			return err
		}
	}

	return nil
}

func verifyCmd(ctx context.Context, deps env, _ []string) error {
	return verify.All(ctx, deps.client.Base, ".") //nolint:wrapcheck // worded by the verify package
}

type publishOpts struct {
	dir  string
	yes  bool
	inCI bool
}

func parsePublish(args []string) (publishOpts, bool) {
	opts := publishOpts{dir: ".", yes: false, inCI: false}
	seenDir := false

	for _, arg := range args {
		switch {
		case arg == "--yes" || arg == "-y":
			opts.yes = true
		case seenDir || strings.HasPrefix(arg, "-"):
			return opts, false
		default:
			opts.dir, seenDir = arg, true
		}
	}

	return opts, true
}

func confirm(stdin io.Reader, out io.Writer, packed *pack.Result) error {
	for _, file := range packed.Files {
		say.Printf(out, "%10d  %s\n", file.Size, file.Path)
	}

	say.Printf(
		out,
		"Publish %s %s with these %d files? [y/N] ",
		packed.Name,
		packed.Version,
		len(packed.Files),
	)

	answer, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && answer == "" {
		return errAborted
	}

	if strings.ToLower(strings.TrimSpace(answer)) != "y" {
		return errAborted
	}

	return nil
}

func prepare(deps env, opts publishOpts) (pack.Result, error) {
	packed, err := pack.Pack(opts.dir)
	if err != nil {
		return packed, err //nolint:wrapcheck // the pack error is already worded for the user
	}

	if !opts.yes && !opts.inCI {
		err = confirm(deps.stdin, deps.stdout, &packed)
	}

	return packed, err
}

func publishCmd(ctx context.Context, deps env, args []string) error {
	opts, ok := parsePublish(args)
	if !ok {
		return errUsage
	}

	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return errUnsupported
	}

	opts.inCI = os.Getenv("GITHUB_ACTIONS") == "true"

	packed, err := prepare(deps, opts)
	if err != nil {
		return err
	}

	raw, err := claims.Gather(ctx, opts.dir)
	if err != nil {
		return err //nolint:wrapcheck // the claims error is already worded for the user
	}

	return upload(ctx, deps, opts, &packed, raw)
}

func upload(
	ctx context.Context,
	deps env,
	opts publishOpts,
	packed *pack.Result,
	raw []byte,
) error {
	pass, err := newLogin(deps.client, deps.stdout).Pass(ctx)
	if err != nil {
		return err //nolint:wrapcheck // the login error is already worded for the user
	}

	owner, _, _ := strings.Cut(packed.Name, "/")
	if !opts.inCI && pass.Login != "" && !strings.EqualFold(owner, pass.Login) {
		return errOrg
	}

	res, err := deps.client.Publish(ctx, pass.Token, packed.Archive, raw)
	if err != nil {
		if opts.inCI {
			return err //nolint:wrapcheck // the hub error is already worded for the user
		}

		return orgHint(err)
	}

	say.Printf(deps.stdout, "Published %s %s\nsha256 %s\nlog entry %d\n%s\n",
		res.Name, res.Version, res.SHA256, res.Index, res.URL)

	return nil
}

func yankCmd(ctx context.Context, deps env, args []string) error {
	return change(ctx, deps, args[0], "Yanked", deps.client.Yank)
}

func unyankCmd(ctx context.Context, deps env, args []string) error {
	return change(ctx, deps, args[0], "Unyanked", deps.client.Unyank)
}

type changeFunc func(ctx context.Context, pass, name, version string) (hub.Published, error)

func validSpec(spec string) bool {
	name, version, found := strings.Cut(spec, "@")
	owner, pkg, slash := strings.Cut(name, "/")

	return found && slash && owner != "" && pkg != "" && version != ""
}

func change(ctx context.Context, deps env, spec, verb string, act changeFunc) error {
	if !validSpec(spec) {
		return errUsage
	}

	name, version, _ := strings.Cut(spec, "@")
	owner, _, _ := strings.Cut(name, "/")

	inCI := os.Getenv("GITHUB_ACTIONS") == "true"

	pass, err := newLogin(deps.client, deps.stdout).Pass(ctx)
	if err != nil {
		return err //nolint:wrapcheck // the login error is already worded for the user
	}

	if !inCI && pass.Login != "" && !strings.EqualFold(owner, pass.Login) {
		return errOrg
	}

	res, err := act(ctx, pass.Token, name, version)
	if err != nil {
		if inCI {
			return err
		}

		return orgHint(err)
	}

	say.Printf(deps.stdout, "%s %s %s\nlog entry %d\n", verb, res.Name, res.Version, res.Index)

	return nil
}

func orgHint(err error) error {
	var refused *hub.RefusedError
	if errors.As(err, &refused) && refused.Status == http.StatusForbidden {
		return errors.Join(err, errOrg)
	}

	return err
}

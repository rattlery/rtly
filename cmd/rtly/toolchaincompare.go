package main

import (
	"context"
	"io"
	"os"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/progress"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const wordCompare = "compare"

// notComparedError is ErrNoToolchain after a no to the download that compare asks for.
type notComparedError struct{}

func (notComparedError) Error() string { return "nothing was downloaded and nothing was compared" }

func (notComparedError) Unwrap() error { return claims.ErrNoToolchain }

// askToCompare lets a download through that is allowed, else asks. A yes here is not saved.
func askToCompare(ctx context.Context, deps env, opts *toolchain.Options, size int64) error {
	bad := unsettled(ctx)
	if bad != nil {
		return bad
	}

	if allowedHere() || projectAllows(opts.Dir) {
		return nil
	}

	if !personThere(ctx, deps) {
		return noCompiler(ctx)
	}

	version, err := comparedVersion(ctx, opts)
	if err != nil {
		return err
	}

	kept := "There is no cache folder, so the download is not kept."
	if opts.Hub.CacheDir != "" {
		kept = "The download stays in " + opts.Hub.CacheDir + " until rtly cache clean."
	}

	stopWaitNote(ctx)
	say.Printf(
		deps.errlog.Writer(),
		"No toolchain of ours is on this machine to compare your build with. "+
			"rtly can download Rattlery's toolchain %s (%s unpacked) and read its hashes. Nothing is installed.\n"+
			"%s\nPress Enter to download it, or n to stop [Y/n] ",
		version,
		progress.Size(size),
		kept,
	)

	yes, err := downloadAnswer(ctx, deps)
	if err == nil && !yes {
		return notComparedError{}
	}

	return err
}

// comparedVersion is the version being fetched. The client has its index already.
func comparedVersion(ctx context.Context, opts *toolchain.Options) (string, error) {
	text := toolchain.Package
	if opts.Pin != "" {
		text += "@" + opts.Pin
	}

	spec, err := fetch.ParseSpec(text)
	if err != nil {
		return "", err //nolint:wrapcheck // worded by fetch
	}

	return opts.Hub.Resolve(ctx, spec) //nolint:wrapcheck // worded by fetch
}

func toolchainCompare(ctx context.Context, deps env, args []string) error {
	if len(args) != 0 {
		return usageError(toolchainUsage)
	}

	rattle, antt := toolchain.OwnPrograms(os.Getenv("RATTLE_HOME"))
	if rattle == "" && antt == "" {
		return claims.ErrNoOwn
	}

	opts, err := toolchainOptions(ctx, deps, ".")
	if err != nil {
		return err
	}

	// Compare only reads, and the question names the version from the index already read.
	opts.Hub.Reuse = true
	downloaded := false

	var refused error

	opts.Hub.Downloading = func(size int64) error {
		refused = askToCompare(ctx, deps, &opts, size)
		if refused != nil {
			return refused
		}

		say.Printf(
			say.Safe(deps.errlog.Writer()),
			"Downloading the Rattle toolchain (%s unpacked) to read its hashes. Nothing is installed.\n",
			progress.Size(size),
		)

		downloaded = true

		return nil
	}

	stated, err := toolchain.Published(ctx, &opts)

	if refused != nil {
		return refused
	}

	if err != nil {
		return err //nolint:wrapcheck // worded by toolchain
	}

	err = sayCompared(deps.stdout, stated, rattle, antt)

	if downloaded && opts.Hub.CacheDir != "" {
		say.Printf(
			say.Safe(deps.errlog.Writer()),
			"The download stays in %s. rtly cache clean removes it.\n",
			opts.Hub.CacheDir,
		)
	}

	return err
}

func sayCompared(out io.Writer, stated *toolchain.Stated, rattle, antt string) error {
	from := ""
	if stated.Info.Commit != "" {
		from = ", built from Rattle commit " + stated.Info.Commit
	}

	say.Printf(out, "Your files beside Rattlery's signed toolchain %s%s:\n", stated.Version, from)

	differs := false

	for _, item := range []struct{ name, path, ours string }{
		{name: "rattle", path: rattle, ours: stated.Info.RattleSHA256},
		{name: anttTool, path: antt, ours: stated.Info.AnttSHA256},
	} {
		other, err := sayBeside(out, item.name, item.path, item.ours)
		if err != nil {
			return err
		}

		differs = differs || other
	}

	if differs {
		say.Printf(out, "Different is not an error: "+
			"another Rattle commit, system or folder path can give other bytes.\n")
	}

	if differs && stated.Installed {
		say.Printf(out, "Ours here is the newest toolchain installed on this machine, "+
			"and a newer one may be published: rtly info %s shows the newest version.\n", toolchain.Package)
	}

	return nil
}

// sayBeside prints one program's two hashes and tells whether they differ.
func sayBeside(out io.Writer, name, path, ours string) (bool, error) {
	if path == "" {
		say.Printf(out, "%s: you have none\n  ours  %s\n", name, ours)

		return false, nil
	}

	yours, err := toolchain.Sum(path)
	if err != nil {
		return false, err //nolint:wrapcheck // names the file
	}

	word := "same"
	if yours != ours {
		word = "different"
	}

	say.Printf(out, "%s: %s\n  ours  %s\n  yours %s %s\n", name, word, ours, yours, path)

	return yours != ours, nil
}

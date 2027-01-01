package main

import (
	"context"
	"io"
	"os"

	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/progress"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/toolchain"
)

const wordCompare = "compare"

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

	downloaded := false

	var refused error

	opts.Hub.Downloading = func(size int64) error {
		refused = beforeDownload(ctx, deps, opts.Dir, opts.Root)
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

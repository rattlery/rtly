package main

import (
	"context"
	"slices"

	"github.com/rattlery/rtly/internal/bazel"
	"github.com/rattlery/rtly/internal/say"
)

const cmdTidy = "tidy"

func onlyWithFix(name string) string {
	if name == cmdTidy {
		return "nothing without --fix. With it, "
	}

	return ""
}

func tidyDoc() doc {
	return doc{
		name:     cmdTidy,
		args:     "[--fix] [--json] [--offline]",
		need:     "",
		summary:  "list packages in MODULE.bazel that nothing uses",
		examples: []string{"rtly tidy", "rtly tidy --fix", "rtly tidy --json"},
		exits:    []int{0, 1, 2},
		notes: "rtly reads every file of the project, those of nested modules and behind links too, " +
			"and what .bazelrc imports or a local_path_override names outside it. " +
			"A package counts as used when a Bazel file or .bazelrc names it outside its own bazel_dep. " +
			"--fix removes a package only when no file names it or a package that would leave with it. " +
			"Where another file names it, a file makes labels in code or one cannot be read, " +
			"rtly says so and leaves the package alone." +
			"\n\n" + jsonNote(),
		hub: false,
	}
}

type unsureJSON struct {
	Package string `json:"package"`
	File    string `json:"file"`
	Reason  string `json:"reason"`
}

func tidyCmd(ctx context.Context, deps env, args []string) error {
	fix := slices.Contains(args, flagFix)
	if len(args) > 1 || len(args) == 1 && !fix {
		entry, _ := docFor(cmdTidy)

		return usageError(extraMessage(entry))
	}

	file, err := readLock()
	if err != nil {
		return err
	}

	idle, err := bazel.Idle(".", file)
	if err != nil {
		return err //nolint:wrapcheck // worded by bazel
	}

	unused, unsure := []string{}, []unsureJSON{}

	for _, one := range idle {
		if one.File == "" {
			unused = append(unused, one.Package)
		} else {
			unsure = append(
				unsure,
				unsureJSON{Package: one.Package, File: one.File, Reason: one.Why},
			)
		}
	}

	deps.put("unused", unused)
	deps.put("unsure", unsure)
	sayIdle(deps, unused, unsure)

	switch {
	case len(unused) == 0:
		return nil
	case fix:
		sayNotAsked(cmdRemove, deps.errlog.Writer())

		return removeCmd(ctx, deps, unused)
	}

	say.Printf(deps.stdout, "rtly tidy --fix removes what is not used.\n")

	return nil
}

func sayIdle(deps env, unused []string, unsure []unsureJSON) {
	if len(unused) == 0 && len(unsure) == 0 {
		say.Printf(deps.stdout, "Nothing to tidy: no unused package in MODULE.bazel.\n"+
			"tidy reads BUILD files, not your code, so a package in deps counts as used: "+
			"rtly remove <name> takes it out.\n")
	}

	for _, name := range unused {
		say.Printf(deps.stdout, "%s is not used by any file of the project.\n", name)
	}

	for _, one := range unsure {
		say.Printf(
			deps.stdout,
			"%s may be used: not certain, %s %s.\n",
			one.Package,
			one.File,
			one.Reason,
		)
	}
}

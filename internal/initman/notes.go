package initman

import (
	"fmt"
	"strings"

	"github.com/rattlery/rtly/internal/claims"
)

const unknownHost = "other"

func tidy(dir string, opts *Options, found origin) {
	dashName(opts, found)
	bareVersion(opts)

	if opts.Name == "" && found.host == unknownHost {
		opts.Notes = append(opts.Notes,
			"origin is not a github.com or gitlab.com owner/repo URL, so pass --name owner/name")
	}

	noteFork(opts, found)
	noteToolchain(dir, opts)
}

// The hub refuses a CI run that publishes under another owner than its repository's.
func noteFork(opts *Options, found origin) {
	owner, pkg, _ := strings.Cut(opts.Name, "/")

	other, _, _ := strings.Cut(found.name, "/")
	if owner == "" || other == "" || strings.EqualFold(owner, other) {
		return
	}

	opts.Notes = append(opts.Notes, fmt.Sprintf(
		"the name is %s but the repository belongs to %s: to publish your own copy, "+
			"run rtly init --name %s/%s",
		opts.Name, other, strings.ToLower(other), pkg,
	))
}

func dashName(opts *Options, found origin) {
	owner, pkg, _ := strings.Cut(opts.Name, "/")

	dashed := strings.NewReplacer("_", "-", ".", "-").Replace(pkg)
	if dashed == pkg || !strings.EqualFold(opts.Name, found.name) {
		return
	}

	opts.Name = owner + "/" + dashed
	opts.Notes = append(opts.Notes, fmt.Sprintf(
		"the repository is %s, and package names take dashes only, so the name is %s",
		found.name,
		opts.Name,
	))
}

func bareVersion(opts *Options) {
	bare, ok := strings.CutPrefix(opts.Version, "v")
	if !ok || bare == "" || bare[0] < '0' || bare[0] > '9' {
		return
	}

	opts.Notes = append(
		opts.Notes,
		fmt.Sprintf("the leading v of version %s was dropped", opts.Version),
	)
	opts.Version = bare
}

func noteToolchain(dir string, opts *Options) {
	if opts.Toolchain != "" {
		return
	}

	_, err := claims.Toolchain(dir)
	if err != nil {
		opts.Notes = append(opts.Notes, fmt.Sprintf(
			"the toolchain could not be worked out, so fix this and run rtly init again: %v", err,
		))
	}
}

package initman

import (
	"fmt"
	"strings"

	"github.com/rattlery/rtly/internal/pack"
)

const unknownHost = "other"

func tidy(opts *Options, found origin) {
	dashName(opts)
	fullVersion(opts)

	if opts.Name == "" && found.host == unknownHost {
		opts.Notes = append(opts.Notes,
			"origin is not a github.com or gitlab.com owner/repo URL, so pass --name owner/name")
	}

	noteFork(opts, found)
	shorten(opts)
}

func shorten(opts *Options) {
	if len(opts.Description) > pack.MaxDescription {
		opts.Description, _ = pack.Fit(opts.Description)
		opts.Notes = append(opts.Notes, pack.CutNote)
	}
}

// The hub refuses a CI run that publishes under another owner than its repository's.
func noteFork(opts *Options, found origin) {
	owner, pkg, _ := strings.Cut(opts.Name, "/")

	other, _, _ := strings.Cut(found.name, "/")
	if found.host == hostGitLab || owner == "" || other == "" || strings.EqualFold(owner, other) {
		return
	}

	opts.Notes = append(opts.Notes, fmt.Sprintf(
		"the name is %s but the repository belongs to %s: to publish your own copy, "+
			"run rtly init --name %s/%s",
		opts.Name, other, strings.ToLower(other), pkg,
	))
}

func dashName(opts *Options) {
	name := strings.NewReplacer("_", "-", ".", "-").Replace(opts.Name)
	if name == opts.Name {
		return
	}

	opts.Notes = append(opts.Notes, fmt.Sprintf(
		"the name %s became %s, since package names use - where others use _ or .", opts.Name, name,
	))
	opts.Name = name
}

func fullVersion(opts *Options) {
	if opts.Version == "" {
		opts.Version = firstVersion
		opts.Notes = append(opts.Notes,
			"no version was found, so it is "+firstVersion+": change it with --version")

		return
	}

	version := strings.TrimPrefix(opts.Version, "v")
	if shortVersion.MatchString(version) {
		version += strings.Repeat(".0", versionDots-strings.Count(version, "."))
	}

	if version != opts.Version {
		opts.Notes = append(opts.Notes,
			fmt.Sprintf("the version %s became %s", opts.Version, version))
		opts.Version = version
	}
}

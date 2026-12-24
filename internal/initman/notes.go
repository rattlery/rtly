package initman

import (
	"fmt"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
)

const unknownHost = "other"

func tidy(opts *Options, found origin) {
	dashName(opts)

	opts.Name = strings.ToLower(opts.Name)

	fullVersion(opts)

	if opts.Name == "" && found.host == unknownHost {
		opts.Notes = append(
			opts.Notes,
			"origin is not a github.com or gitlab.com owner/repo URL, so pass --name github.com/owner/name",
		)
	}

	noteFork(opts, found)

	if warning := Unpublishable(opts.Name); warning != "" {
		opts.Notes = append(opts.Notes, warning)
	}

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
	scope, pkg := lock.SplitName(opts.Name)
	owner := manifest.Account(scope)

	other, _ := lock.SplitName(found.name)
	other = manifest.Account(other)

	if found.host == hostGitLab || owner == "" || other == "" || strings.EqualFold(owner, other) {
		return
	}

	opts.Notes = append(opts.Notes, fmt.Sprintf(
		"the name is %s but the repository belongs to %s: to publish your own copy, "+
			"run rtly init --name github.com/%s/%s",
		opts.Name, other, strings.ToLower(other), pkg,
	))
}

func dashName(opts *Options) {
	dashes := strings.NewReplacer("_", "-", ".", "-")

	name := dashes.Replace(opts.Name)
	if owner, pkg := lock.SplitName(opts.Name); manifest.HasHost(owner) {
		name = owner + "/" + dashes.Replace(pkg)
	}

	if name == opts.Name {
		return
	}

	opts.Notes = append(opts.Notes, fmt.Sprintf(
		"the name %s became %s, since package names use - where others use _ or .", opts.Name, name,
	))
	opts.Name = name
}

func spelledOut(version string) string {
	version = strings.TrimPrefix(version, "v")
	if shortVersion.MatchString(version) {
		version += strings.Repeat(".0", versionDots-strings.Count(version, "."))
	}

	return version
}

// ModuleVersion is the version MODULE.bazel states, as rattlery.json would spell it, or empty.
func ModuleVersion(dir string) string {
	return spelledOut(moduleField(dir, moduleVersion))
}

func noteVersionWinner(dir, given, old string, opts *Options) {
	module := ModuleVersion(dir)

	switch {
	case module == "":
	case given != "" && spelledOut(given) != module:
		opts.Notes = append(opts.Notes, "--version "+given+" won over MODULE.bazel's "+module+
			", which a plain rtly init puts back: set the version in MODULE.bazel too")
	case given == "" && old != "" && old != module:
		opts.Notes = append(
			opts.Notes,
			"MODULE.bazel won over rattlery.json: the version goes from "+
				old+" to "+module,
		)
	default:
	}
}

func fullVersion(opts *Options) {
	if opts.Version == "" {
		opts.Version = firstVersion
		opts.Notes = append(opts.Notes,
			"no version was found, so it is "+firstVersion+": change it with --version")

		return
	}

	version := spelledOut(opts.Version)
	if version != opts.Version {
		opts.Notes = append(opts.Notes,
			fmt.Sprintf("the version %s became %s", opts.Version, version))
		opts.Version = version
	}
}

package initman

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/pack"
	"golang.org/x/mod/semver"
)

const unknownHost = "other"

func tidy(opts *Options, found origin, newestTag, free string) {
	dashName(opts)

	opts.Name = strings.ToLower(opts.Name)

	fullVersion(opts, newestTag, free)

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
	return spelledOut(moduleField(dir, "version"))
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

// TagAhead is the newer tag that a first version does not come after, or empty.
func TagAhead(ctx context.Context, dir, version string) string {
	newest := newestTag(ctx, dir)
	if version != firstVersion || ModuleVersion(dir) != "" || newest == "" {
		return ""
	}

	tag := "v" + strings.TrimPrefix(strings.TrimPrefix(newest, TagPrefix(dir)), "v")
	if semver.Compare(tag, "v"+version) <= 0 {
		return ""
	}

	return newest
}

// FreeVersion is the patch version after both version and the newest tag, or empty.
func FreeVersion(ctx context.Context, dir, version string) string {
	newest := "v" + strings.TrimPrefix(strings.TrimPrefix(newestTag(ctx, dir), TagPrefix(dir)), "v")
	if semver.Compare(newest, "v"+version) > 0 {
		return NextPatch(strings.TrimPrefix(newest, "v"))
	}

	return NextPatch(version)
}

// NextPatch is what rtly bump patch makes of version, or empty where it cannot count.
func NextPatch(version string) string {
	canonical := semver.Canonical("v" + version)
	pre := semver.Prerelease(canonical)
	core := strings.TrimPrefix(strings.TrimSuffix(canonical, pre), "v")

	dot := strings.LastIndex(core, ".")
	if pre != "" || dot < 0 {
		return core
	}

	patch, err := strconv.Atoi(core[dot+1:])
	if err != nil {
		return ""
	}

	return core[:dot+1] + strconv.Itoa(patch+1)
}

// PlainTag is the newest v tag of a repository whose package in dir needs a prefixed one, or empty.
func PlainTag(ctx context.Context, dir string) string {
	if TagPrefix(dir) == "" {
		return ""
	}

	return newestWith(ctx, dir, "")
}

// newestTag is the highest release tag of the package in dir, or empty.
func newestTag(ctx context.Context, dir string) string {
	return newestWith(ctx, dir, TagPrefix(dir))
}

func newestWith(ctx context.Context, dir, prefix string) string {
	out, err := pack.Git(ctx, dir, "tag", "--list")
	if err != nil {
		return ""
	}

	newest, found := "", ""

	for tag := range strings.FieldsSeq(string(out)) {
		rest, mine := strings.CutPrefix(tag, prefix)
		version := "v" + strings.TrimPrefix(rest, "v")

		if mine && semver.IsValid(version) && strings.Count(version, ".") >= versionDots &&
			(newest == "" || semver.Compare(version, newest) > 0) {
			newest, found = version, tag
		}
	}

	return found
}

func fullVersion(opts *Options, newestTag, free string) {
	if opts.Version == "" {
		opts.Version = firstVersion

		note := "no package version was found, so yours is " + firstVersion + ": change it with --version"
		if newestTag != "" {
			note = "no package version was found, so yours is " + firstVersion + ", but the newest tag is " +
				newestTag + ": pass --version " + free
		}

		opts.Notes = append(opts.Notes, note)

		return
	}

	version := spelledOut(opts.Version)
	if version != opts.Version {
		opts.Notes = append(opts.Notes,
			fmt.Sprintf("the version %s became %s", opts.Version, version))
		opts.Version = version
	}
}

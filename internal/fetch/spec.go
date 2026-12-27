package fetch

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/rattlery/core/manifest"
	"github.com/rattlery/rtly/internal/lock"
	"golang.org/x/mod/semver"
)

var hexRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

type Spec struct {
	Owner   string
	Name    string
	Version string
	//exhaustruct:optional
	Signed string
	//exhaustruct:optional
	Moved int64
}

func (s Spec) Full() string { return s.Owner + "/" + s.Name }

// SignedName is the name the publisher signed, which differs from Full for a moved version.
func (s Spec) SignedName() string {
	if s.Signed != "" {
		return s.Signed
	}

	return s.Full()
}

// FromAddress takes the package name out of a pasted https address of its repository.
func FromAddress(text string) string {
	pasted, found := strings.CutPrefix(text, "https://")
	if !found {
		return text
	}

	base, version, hasAt := strings.Cut(pasted, "@")
	name := strings.TrimSuffix(strings.TrimSuffix(base, "/"), ".git")

	if hasAt {
		name += "@" + version
	}

	return name
}

// Unknown is the error for a name without its host, and nil for any other text.
func Unknown(text string) error {
	base, version, hasAt := strings.Cut(strings.ToLower(text), "@")

	full := lock.Moved(base)
	if full == base {
		return nil
	}

	if hasAt {
		full += "@" + version
	}

	return UnknownAs(text, full)
}

// UnknownAs says that typed names nothing and what to type instead.
func UnknownAs(typed, full string) error {
	return Fail(ErrUsage, fmt.Sprintf("unknown name %q: type it in full, %s", typed, full))
}

func ParseSpec(text string) (Spec, error) {
	base, version, hasAt := strings.Cut(text, "@")
	found := strings.Contains(base, "/")

	if !found && lock.NameRE.MatchString(base) {
		return Spec{Owner: "", Name: "", Version: ""}, fmt.Errorf(
			"%w: %q has no owner, names are github.com/owner/name: try rtly search %s",
			ErrUsage,
			base,
			base,
		)
	}

	err := Unknown(text)
	if err != nil {
		return Spec{Owner: "", Name: "", Version: ""}, err
	}

	owner, name, valid := fullParts(base)
	if !valid {
		if hint := NearSpec(text); hint != "" {
			return Spec{Owner: "", Name: "", Version: ""},
				fmt.Errorf("%w: %q is not a package: it is written %s", ErrUsage, text, hint)
		}

		return Spec{Owner: "", Name: "", Version: ""},
			fmt.Errorf(
				"%w: want github.com/owner/name[@version] in lowercase letters, digits and dashes, got %q",
				ErrUsage,
				text,
			)
	}

	if hasAt && !lock.VersionRE.MatchString(version) {
		return Spec{Owner: "", Name: "", Version: ""}, badVersion(base, version)
	}

	return Spec{Owner: owner, Name: name, Version: version}, nil
}

func badVersion(base, version string) error {
	if version == "" {
		return fmt.Errorf(
			"%w: %q has an @ but no version: write %s@1.2.0, or drop the @",
			ErrUsage, base+"@", base,
		)
	}

	hint := "use x.y.z, such as 1.2.0"
	if bare := strings.TrimLeft(version, "=v"); lock.VersionRE.MatchString(bare) {
		hint = "write " + base + "@" + bare
	} else if version[0] >= '0' && version[0] <= '9' {
		hint += ", or rtly add " + base + "@^" + version + " for a range"
	}

	return fmt.Errorf("%w: %q is not a version: %s", ErrUsage, version, hint)
}

// NearSpec is the valid spelling of a name without its host, in capitals or with pip's ==, or "".
func NearSpec(text string) string {
	near := strings.Replace(strings.ToLower(text), "==", "@", 1)
	typed, version, hasAt := strings.Cut(near, "@")
	base := lock.Moved(typed)
	_, _, valid := fullParts(base)

	near = base
	if hasAt {
		near += "@" + version
	}

	if near == text || !valid {
		return ""
	}

	return near
}

//nolint:gocritic,revive // nonamedreturns forbids the names it asks for
func fullParts(typed string) (string, string, bool) {
	owner, name, err := manifest.ParseName(FromAddress(typed))

	return owner, name, err == nil && manifest.HasHost(owner)
}

type indexRow struct {
	Name       string `json:"name"`
	Vers       string `json:"vers"`
	SHA256     string `json:"sha256"`
	Tier       string `json:"tier"`
	YankReason string `json:"yank_reason"` //nolint:tagliatelle // the index row format fixes this name
	Signed     string `json:"signed"`
	Module     string `json:"module"`
	Moved      int64  `json:"moved"`
	Size       int64  `json:"size"`
	Index      int64  `json:"index"`
	Yanked     bool   `json:"yanked"`
	Names      bool   `json:"names"`
	RepoRules  bool   `json:"repo_rules"` //nolint:tagliatelle // the index row format fixes this name
}

func normHex(text string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(text)), "sha256:")
}

func parseIndex(body []byte, spec Spec) ([]indexRow, error) {
	var rows []indexRow

	scan := bufio.NewScanner(bytes.NewReader(body))
	scan.Buffer(nil, maxSmall)

	for scan.Scan() {
		line := bytes.TrimSpace(scan.Bytes())
		if len(line) == 0 {
			continue
		}

		var row indexRow

		err := json.Unmarshal(line, &row)
		if err != nil {
			return nil, fmt.Errorf("%w: sparse index line: %w", ErrVerify, err)
		}

		row.SHA256 = normHex(row.SHA256)

		valid := row.Name == spec.Full() && lock.VersionRE.MatchString(row.Vers) &&
			hexRE.MatchString(row.SHA256) && row.Index >= 0 && row.movedAs(spec.Full())
		if !valid {
			return nil, fmt.Errorf(
				"%w: sparse index line for %s is not valid",
				ErrVerify,
				spec.Full(),
			)
		}

		rows = append(rows, row)
	}

	err := scan.Err()
	if err != nil {
		return nil, fmt.Errorf("%w: sparse index: %w", ErrVerify, err)
	}

	return rows, nil
}

func (r *indexRow) movedAs(full string) bool {
	short, long := lock.Modules(full)

	return (r.Module == "" || r.Module == short || r.Module == long) &&
		(r.Signed == "" && r.Moved == 0 || r.Signed == lock.ShortName(full) && r.Moved > 0)
}

func (r *indexRow) of(spec Spec) Spec {
	spec.Signed, spec.Moved = r.Signed, r.Moved

	return spec
}

func pick(rows []indexRow, spec Spec) (indexRow, error) {
	var best *indexRow

	for i := range rows {
		row := &rows[i]

		if spec.Version != "" {
			if row.Vers == spec.Version {
				return *row, nil
			}

			continue
		}

		if row.Yanked {
			continue
		}

		if best == nil || newer(row.Vers, best.Vers) {
			best = row
		}
	}

	if best == nil && spec.Version != "" {
		return indexRow{}, Fail(ErrRefused, fmt.Sprintf(
			"%s@%s not found: the package exists on the hub, but not that version%s",
			spec.Full(), spec.Version, publishedList(rows),
		))
	}

	if best == nil {
		return indexRow{}, Fail(ErrRefused, fmt.Sprintf(
			"no version of %s can be installed: none is published, or every one is yanked",
			spec.Full(),
		))
	}

	return *best, nil
}

func publishedList(rows []indexRow) string {
	if len(rows) == 0 {
		return ""
	}

	versions := make([]string, 0, len(rows))
	for i := range rows {
		versions = append(versions, rows[i].Vers)
	}

	return " (published: " + strings.Join(versions, ", ") + ")"
}

func newer(left, right string) bool {
	preLeft, preRight := semver.Prerelease("v"+left) != "", semver.Prerelease("v"+right) != ""
	if preLeft != preRight {
		return preRight
	}

	return semver.Compare("v"+left, "v"+right) > 0
}

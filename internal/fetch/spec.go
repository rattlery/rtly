package fetch

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/rattlery/rtly/internal/lock"
	"golang.org/x/mod/semver"
)

var hexRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

type Spec struct {
	Owner   string
	Name    string
	Version string
}

func (s Spec) Full() string { return s.Owner + "/" + s.Name }

func ParseSpec(text string) (Spec, error) {
	base, version, hasAt := strings.Cut(text, "@")
	owner, name, found := strings.Cut(base, "/")

	if !found && lock.NameRE.MatchString(base) {
		return Spec{Owner: "", Name: "", Version: ""}, fmt.Errorf(
			"%w: %q has no owner, names are owner/name: try rtly search %s", ErrUsage, base, base,
		)
	}

	if !found || !lock.OwnerRE.MatchString(owner) || !lock.NameRE.MatchString(name) {
		if hint := nearSpec(text); hint != "" {
			return Spec{Owner: "", Name: "", Version: ""},
				fmt.Errorf("%w: %q is not a package: try %s", ErrUsage, text, hint)
		}

		return Spec{Owner: "", Name: "", Version: ""},
			fmt.Errorf(
				"%w: want owner/name[@version] in lowercase letters, digits and dashes, got %q",
				ErrUsage, text,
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

// nearSpec is the valid spelling of pip's == or of a name in capitals, or "".
func nearSpec(text string) string {
	near := strings.Replace(strings.ToLower(text), "==", "@", 1)
	base, _, _ := strings.Cut(near, "@")
	owner, name, found := strings.Cut(base, "/")

	if near == text || !found || !lock.OwnerRE.MatchString(owner) ||
		!lock.NameRE.MatchString(name) {
		return ""
	}

	return near
}

type indexRow struct {
	Name       string `json:"name"`
	Vers       string `json:"vers"`
	SHA256     string `json:"sha256"`
	Tier       string `json:"tier"`
	YankReason string `json:"yank_reason"` //nolint:tagliatelle // the index row format fixes this name
	Size       int64  `json:"size"`
	Index      int64  `json:"index"`
	Yanked     bool   `json:"yanked"`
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
			hexRE.MatchString(row.SHA256) && row.Index >= 0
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
	for _, row := range rows {
		versions = append(versions, row.Vers)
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

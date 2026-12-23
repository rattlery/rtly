// Package constraint reads version ranges such as ^1.2, ~1.2.3 and >=1.0,<2.
package constraint

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/mod/semver"
)

const parts = 3

// ErrRange is a range that cannot be read.
var ErrRange = errors.New("not a version range")

var term = regexp.MustCompile(
	`^(\^|~|>=|<=|>|<|=)\s*(\d+)(?:\.(\d+))?(?:\.(\d+))?(-[0-9A-Za-z.-]+)?$`,
)

type comparator struct {
	op      string
	version string
}

// Is reports whether text reads as a range and not as one exact version.
func Is(text string) bool {
	return text != "" && strings.ContainsRune("^~<>=", rune(text[0]))
}

var gap = regexp.MustCompile(`(\^|~|>=|<=|>|<|=)\s+`)

// Canonical joins the terms with spaces, so a range holds no comma.
func Canonical(text string) string {
	return strings.Join(
		strings.Fields(gap.ReplaceAllString(strings.ReplaceAll(text, ",", " "), "$1")),
		" ",
	)
}

func Pinned(text string) (string, bool) {
	version, exact := strings.CutPrefix(Canonical(text), "=")

	return version, exact && semver.Canonical("v"+version) == "v"+version
}

func Above(text, version string) bool {
	list, err := parse(text)
	if err != nil {
		return false
	}

	for _, item := range list {
		if !strings.HasPrefix(item.op, "<") && !holds(item, "v"+version) {
			return false
		}
	}

	return true
}

func parse(text string) ([]comparator, error) {
	var out []comparator

	for raw := range strings.SplitSeq(Canonical(text), " ") {
		match := term.FindStringSubmatch(raw)
		if match == nil {
			return nil, fmt.Errorf(
				"%w: %q: use forms such as ^1.2, ~1.2.3 or \">=1.0 <2\"",
				ErrRange,
				text,
			)
		}

		out = append(out, expand(match[1], match[2:2+parts], match[2+parts])...)
	}

	return out, nil
}

func expand(operator string, given []string, pre string) []comparator {
	var nums [parts]int

	count := 0

	for i, text := range given {
		if text != "" {
			nums[i], _ = strconv.Atoi(text) //nolint:errcheck // the pattern took digits only
			count = i + 1
		}
	}

	low := format(nums) + pre

	switch operator {
	case "^":
		at := 0
		for at < count-1 && nums[at] == 0 {
			at++
		}

		return []comparator{{">=", low}, {"<", bump(nums, at)}}
	case "~":
		return []comparator{{">=", low}, {"<", bump(nums, min(1, count-1))}}
	case "=":
		if count < parts {
			return []comparator{{">=", low}, {"<", bump(nums, count-1)}}
		}

		return []comparator{{"=", low}}
	default:
		return []comparator{{operator, low}}
	}
}

func format(nums [parts]int) string {
	return fmt.Sprintf("v%d.%d.%d", nums[0], nums[1], nums[2])
}

func bump(nums [parts]int, at int) string {
	nums[at]++
	for i := at + 1; i < parts; i++ {
		nums[i] = 0
	}

	return format(nums)
}

// Check returns why text is not a range.
func Check(text string) error {
	_, err := parse(text)

	return err
}

// Match reports whether version is in the range. A pre-release matches only
// a range that names a pre-release of the same version.
func Match(text, version string) bool {
	list, err := parse(text)
	if err != nil {
		return false
	}

	found := "v" + version
	asked := semver.Prerelease(found) == ""

	for _, item := range list {
		if !holds(item, found) {
			return false
		}

		if semver.Prerelease(item.version) != "" && core(item.version) == core(found) {
			asked = true
		}
	}

	return asked
}

func core(version string) string {
	base, _, _ := strings.Cut(semver.Canonical(version), "-")

	return base
}

func holds(item comparator, version string) bool {
	order := semver.Compare(version, item.version)

	switch item.op {
	case ">=":
		return order >= 0
	case "<=":
		return order <= 0
	case ">":
		return order > 0
	case "<":
		return order < 0
	default:
		return order == 0
	}
}

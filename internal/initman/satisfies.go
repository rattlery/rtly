package initman

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	comparatorRE = regexp.MustCompile(
		`^(>=|<=|>|<|=|\^|~)?\s*v?(\d{1,9})(?:\.(\d{1,9}|\*|x))?(?:\.(\d{1,9}|\*|x))?$`)
	releaseRE = regexp.MustCompile(`^(\d{1,9})\.(\d{1,9})\.(\d{1,9})$`)
)

// tildeParts is how many stated parts a ~ range keeps.
const tildeParts = 2

type triple [3]int

func (t triple) compare(other triple) int { return slices.Compare(t[:], other[:]) }

// Satisfies tells whether version is in the range want, read as Cargo reads it. A range that
// cannot be read takes nothing.
func Satisfies(version, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" || want == "*" || want == version || want == "="+version {
		return true
	}

	found := releaseRE.FindStringSubmatch(version)
	if found == nil {
		return false
	}

	has := triple{number(found[1]), number(found[2]), number(found[3])}

	for part := range strings.SplitSeq(want, ",") {
		if !meets(has, strings.TrimSpace(part)) {
			return false
		}
	}

	return true
}

func number(text string) int {
	out, _ := strconv.Atoi(text) //nolint:errcheck // the pattern takes digits only

	return out
}

// comparator is one part of a range: the version filled with zeros and how many parts it states.
type comparator struct {
	operator string
	low      triple
	given    int
}

func bound(part string) (comparator, bool) {
	var out comparator

	found := comparatorRE.FindStringSubmatch(part)
	if found == nil {
		return out, false
	}

	out.operator = found[1]

	for _, text := range found[2:] {
		if text == "" || text == "*" || text == "x" {
			break
		}

		out.low[out.given] = number(text)
		out.given++
	}

	return out, true
}

func meets(has triple, part string) bool {
	want, ok := bound(part)

	return ok && want.takes(has)
}

func (c comparator) takes(has triple) bool {
	order := has.compare(c.low)

	switch c.operator {
	case ">=", "<":
		return (order >= 0) == (c.operator == ">=")
	case ">", "<=":
		// Every version that agrees in the stated parts counts as the bound itself.
		above := order > 0 && !c.same(has, c.given)

		return above == (c.operator == ">")
	case "=":
		return c.same(has, c.given)
	case "~":
		return order >= 0 && c.same(has, min(c.given, tildeParts))
	default:
		return order >= 0 && c.same(has, c.caretParts())
	}
}

func (c comparator) same(has triple, parts int) bool {
	return slices.Equal(has[:parts], c.low[:parts])
}

// caretParts is up to the first part that is not zero, which must not change.
func (c comparator) caretParts() int {
	first := slices.IndexFunc(c.low[:c.given], func(n int) bool { return n != 0 })

	return min(cmp.Or(first+1, c.given), c.given)
}

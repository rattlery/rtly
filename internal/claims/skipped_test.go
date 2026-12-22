package claims_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/claims"
)

func TestSkippedLibrariesAreGroupedByReason(t *testing.T) {
	t.Parallel()

	const more = 20

	warnings := make([]string, 0, more)

	warnings = append(warnings,
		`"a/BUILD" line 1: the rattle_library "a" is not claimed: it sets x`,
		`"b/BUILD" line 2: the rattle_library "b" is not claimed: it sets x`,
		`"c/BUILD" line 3: it does more, so no library of this file is claimed`,
	)
	for idx := range more {
		warnings = append(warnings, fmt.Sprintf(`the rattle_library "n" is not claimed: %d`, idx))
	}

	got := claims.Group(warnings)
	if len(got) != 1 || !strings.Contains(got[0], "a, b: it sets x") ||
		!strings.Contains(got[0], "c/BUILD: it does more") || strings.Count(got[0], "\n") > 9 {
		t.Errorf("%q", got)
	}
}

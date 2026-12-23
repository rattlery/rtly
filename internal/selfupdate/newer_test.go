package selfupdate_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/selfupdate"
)

func TestNewerNeverGoesBackFromAPreRelease(t *testing.T) {
	t.Parallel()

	for current, want := range map[string]bool{
		"v0.9.3-0.20261223000000-9541cc8abcde+dirty": false,
		"0.9.3-rc.1": false,
		"0.9.2":      false,
		"0.9.1":      true,
		"0.9.2-rc.1": true,
		"dev":        true,
	} {
		if got := selfupdate.Newer("0.9.2", current); got != want {
			t.Errorf("%s: %v", current, got)
		}
	}
}

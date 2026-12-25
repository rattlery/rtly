package claims

import "testing"

func TestACloneIsToldEachStepOnceAndWhatIsMissing(t *testing.T) {
	t.Parallel()

	for _, one := range []struct {
		want                string
		packages, installed bool
	}{
		{"the Rattle toolchain is not installed, so run rtly toolchain install", true, false},
		{"the packages and the Rattle toolchain are not installed, " +
			"so run rtly fetch, then rtly toolchain install", false, false},
		{"run rtly fetch", false, true},
		{"run rtly fetch", true, true},
	} {
		if got := cloneAdvice(one.packages, one.installed); got != one.want {
			t.Errorf("%v %v: %q", one.packages, one.installed, got)
		}
	}
}

package claims

import "testing"

func TestACloneIsToldEachStepOnceAndWhatIsMissing(t *testing.T) {
	t.Parallel()

	for _, one := range []struct {
		step, want          string
		packages, installed bool
	}{
		{"rtly fetch", "the Rattle toolchain is not installed, so run rtly toolchain install", true, false},
		{"rtly fetch", "the packages and the Rattle toolchain are not installed, " +
			"so run rtly fetch, then rtly toolchain install", false, false},
		{"rtly lock", "run rtly lock", false, true},
		{"rtly fetch", "run rtly fetch", true, true},
	} {
		if got := cloneAdvice(one.step, one.packages, one.installed); got != one.want {
			t.Errorf("%v %v: %q", one.packages, one.installed, got)
		}
	}
}

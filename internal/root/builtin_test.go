package root_test

import (
	"testing"

	"github.com/rattlery/rtly/internal/root"
)

func TestBuiltinKeyParses(t *testing.T) {
	t.Parallel()

	_, err := root.Builtin()
	if err != nil {
		t.Fatal(err)
	}
}

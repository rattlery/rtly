package toolchain_test

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/toolchain"
)

func TestDefaultRootWithoutAHomeSaysWhatToSet(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")

	_, err := toolchain.DefaultRoot()
	if err == nil || !strings.Contains(err.Error(), "set HOME (USERPROFILE on Windows)") {
		t.Fatal(err)
	}
}

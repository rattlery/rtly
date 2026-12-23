package claims_test

import (
	"strings"
	"testing"

	core "github.com/rattlery/core/claims"
	"github.com/rattlery/rtly/internal/claims"
)

func TestCutNoteSaysWhenCoreCutAName(t *testing.T) {
	t.Parallel()

	long := `{"name":"` + core.Name(strings.Repeat("a", 2000)) + `"}`
	if claims.CutNote([]byte(long)) == "" || claims.CutNote([]byte(`{"name":"short"}`)) != "" {
		t.Fatal(long)
	}
}

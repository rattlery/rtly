package verify_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/verify"
)

func TestAllRefusesADisputedVersionWhenAsked(t *testing.T) {
	t.Parallel()

	proj := installed(t)
	proj.hub.Package = `{"versions":[{"version":"1.0.0","disputed":"wrong claim"}]}`

	err := os.WriteFile(
		filepath.Join(proj.dir, "rtly.toml"), []byte("refuse_disputed = true\n"), 0o600,
	)
	if err != nil {
		t.Fatal(err)
	}

	err = verify.AllWith(context.Background(), proj.hub.Client(), proj.dir)
	if !errors.Is(err, fetch.ErrRefused) ||
		!strings.Contains(err.Error(), "github.com/acme/lib@1.0.0 is disputed: wrong claim") {
		t.Fatal(err)
	}
}

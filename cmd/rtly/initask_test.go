package main

import (
	"io"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/initman"
)

func TestAskMissingAsksOnlyForWhatIsMissing(t *testing.T) {
	t.Parallel()

	opts := new(initman.Options)
	opts.Name = "a/b"

	if !askMissing(strings.NewReader("Words\nISC\n"), io.Discard, opts) ||
		opts.Name != "a/b" || opts.Description != "Words" || opts.License != "ISC" {
		t.Errorf("%+v", opts)
	}
}

package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/pack"
)

func TestPublishReportsPlatformAndManifestTogether(t *testing.T) {
	t.Parallel()

	_, err := prepare(
		t.Context(),
		env{stdin: nil, stdout: nil, errlog: nil, client: nil, canPublish: false, progress: nil},
		&publishOpts{
			bundle:  nil,
			dir:     t.TempDir(),
			confirm: "",
			yes:     false,
			inCI:    false,
			dryRun:  false,
		},
	)
	if !errors.Is(err, errUnsupported) || !errors.Is(err, pack.ErrNoManifest) {
		t.Fatalf("err %v", err)
	}

	if !strings.Contains(err.Error(), "2 things stop the publish") {
		t.Errorf("err %v", err)
	}
}

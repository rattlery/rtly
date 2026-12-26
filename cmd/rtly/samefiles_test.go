package main

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

func TestALostArchiveUploadAsksForTheSameFiles(t *testing.T) {
	t.Parallel()

	lost := &hub.NetworkError{Err: nil, Msg: "no answer", MayHaveArrived: true}

	got := publishFix(
		lost,
		publishRun{archive: true, signed: true, ci: false, gitlab: false, elsewhere: false},
	)
	if !strings.Contains(got, "publish the same files again") {
		t.Error(got)
	}
}

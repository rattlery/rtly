package main

import (
	"strings"
	"testing"

	"github.com/rattlery/rtly/internal/hub"
)

func TestALostArchiveUploadAsksForTheSameFiles(t *testing.T) {
	t.Parallel()

	lost := &hub.NetworkError{Msg: "no answer", MayHaveArrived: true}

	got := publishFix(lost, publishRun{archive: true, signed: true})
	if !strings.Contains(got, "publish the same files again") {
		t.Error(got)
	}
}

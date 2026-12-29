package main

import (
	"bytes"
	"context"
	"log"
	"strings"
	"testing"
)

func TestForkNoticeIsOneLineAndNotSaidTwice(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeFile(t, dir+"/rattlebell.json", `{"rattle":"rattle-foundation@0.1.0"}`)

	var stdout, stderr bytes.Buffer

	run(context.Background(), []string{"init", dir}, strings.NewReader(""), &stdout, &stderr)

	if got := strings.Count(stderr.String(), "rattle-foundation compiler"); got != 1 {
		t.Fatalf("init said it %d times: %q", got, stderr.String())
	}

	stderr.Reset()

	var errlog bytes.Buffer

	sayFork(env{
		stdin: nil, stdout: nil, errlog: log.New(&errlog, "", 0), progress: nil, client: nil,
		canPublish: false,
	}, dir, []string{"Written for the rattle-foundation compiler."})

	if errlog.Len() != 0 {
		t.Fatalf("said after the hub did: %q", errlog.String())
	}
}

package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestUpdateSaysWhenAClaimNowAssumesForeignCode(t *testing.T) { //nolint:paralleltest // t.Chdir
	noted := strings.Replace(provedClaims, `"status":"proved"`,
		`"status":"proved","scope":"assumes foreign code"`, 1)
	client, out, pkg := updateFixture(t, 200*time.Hour, noted)

	_, err := updateOne(context.Background(), env{
		stdin: nil, stdout: out, errlog: nil, client: nil, canPublish: false, progress: nil,
	}, client, &pkg, applyUpdate)
	if err != nil {
		t.Fatal(err)
	}

	has(t, out.String(), "Warning: github.com/acme/lib 1.1.0 now says that",
		"assumes foreign code, which 1.0.0 did not say")
}

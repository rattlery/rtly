package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
)

func TestRangeHoldsUpdateAndLatestMovesIt(t *testing.T) { //nolint:paralleltest // t.Chdir
	client, out, pkg := updateFixture(t, 200*time.Hour, provedClaims)
	deps := env{
		stdin: nil, stdout: out, errlog: nil, client: nil,
		canPublish: false, progress: nil,
	}

	plansWithinTheRange(t, client)

	writeFile(t, "rtly.toml", "dependencies = [\"github.com/acme/lib@~1.0\"]\n")

	changed, err := updateOne(context.Background(), deps, client, &pkg, applyUpdate)
	if err != nil || changed ||
		!strings.Contains(
			out.String(),
			"github.com/acme/lib stays at 1.0.0 (rtly.toml: ~1.0). To take ",
		) {
		t.Fatal(changed, err, out)
	}

	changed, err = updateOne(context.Background(), deps, client, &pkg, latestUpdate)
	if err != nil || !changed {
		t.Fatal(changed, err, out)
	}

	out.Reset()

	err = sayHeld(context.Background(), deps, client, "github.com/acme/lib", ver100, "=1.0.0")
	if err != nil ||
		!strings.Contains(
			out.String(),
			"github.com/acme/lib stays at 1.0.0 (rtly.toml: =1.0.0). To take 1.1.0: ",
		) {
		t.Fatal(err, out)
	}

	addsARow(t, deps)

	got, err := os.ReadFile("rtly.toml")
	if err != nil || !bytes.Contains(got, []byte(`"github.com/acme/lib@^1.1.0"`)) {
		t.Fatal(string(got), err)
	}
}

func plansWithinTheRange(t *testing.T, client *fetch.Client) {
	t.Helper()

	spec, want, err := planAdd(context.Background(), client, "github.com/acme/lib@~1.0")
	if err != nil || spec != lib100 || want.rng != "~1.0" {
		t.Fatal(spec, want, err)
	}
}

func addsARow(t *testing.T, deps env) {
	t.Helper()

	reply := map[string]any{}
	deps.stdout = replyInto(io.Discard, reply)
	deps.add(updatedKey, "row")

	if rows, found := reply[updatedKey].([]any); !found || len(rows) != 1 {
		t.Fatal(reply)
	}
}

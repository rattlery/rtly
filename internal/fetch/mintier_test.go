package fetch_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

const ciPublisher = `{"ci":"acme/lib","ref":"refs/tags/v1","sha":"abc"}`

func floorDir(t *testing.T, floor string) string {
	t.Helper()

	dir := t.TempDir()

	err := os.WriteFile(
		filepath.Join(dir, "rtly.toml"),
		[]byte("min_tier = \""+floor+"\"\n"),
		0o600,
	)
	if err != nil {
		t.Fatal(err)
	}

	return dir
}

func TestMinTierReCheckedNeedsALoggedMatch(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "", ciPublisher)
	stated := func(index int64) string {
		return fmt.Sprintf(`{"versions":[{"version":%q,"recheck":{"log_index":%d}}]}`, v100, index)
	}

	hub.Package = stated(hub.Index)

	_, err := hub.Client().Add(context.Background(), floorDir(t, "re-checked"), acmeLib)
	if fetch.ExitCode(err) != fetch.ExitRefused {
		t.Fatalf("the hub's word alone met re-checked: %v", err)
	}

	hub.Package = stated(hub.Append(t, fmt.Sprintf(
		`{"kind":"recheck","name":%q,"version":%q,"sha256":%q,"result":"match","total":1}`,
		acmeLib, v100, hub.Sum,
	)))

	_, err = hub.Client().Add(context.Background(), floorDir(t, "re-checked"), acmeLib)
	if err != nil {
		t.Fatal(err)
	}
}

func TestMinTierJudgesTheLoggedPublisherNotTheHubRow(t *testing.T) {
	t.Parallel()

	hub := importedHub(t, "", ciPublisher)

	_, err := hub.Client().Add(context.Background(), floorDir(t, "ci-built"), acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	_, err = importedHub(t, "", `{"github":"someone"}`).Client().
		Add(context.Background(), floorDir(t, "ci-built"), acmeLib)
	if fetch.ExitCode(err) != fetch.ExitRefused {
		t.Fatalf("a login publish met ci-built: %v", err)
	}
}

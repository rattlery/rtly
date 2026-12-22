package fetch_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const v110 = "1.1.0"

func clock() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) }

func TestAddTakesTheNewestVersionHoweverFresh(t *testing.T) {
	t.Parallel()

	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		v100: {
			Time:   time.Now().Add(-200 * time.Hour),
			Claims: `{}`,
			Data:   fetchtest.TarWith(t, "module a\n"),
		},
		v110: {Time: time.Now(), Claims: `{}`, Data: fetchtest.TarWith(t, "module b\n")},
	})

	res, err := hub.Client().Add(context.Background(), t.TempDir(), acmeLib)
	if err != nil || res.Version != v110 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestClaimsOverOneMegabyteAreRead(t *testing.T) {
	t.Parallel()

	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		v100: {
			Time: clock(),
			Claims: `{"properties":[{"name":"safe","says":"` +
				strings.Repeat("x", 8<<20) + `"}]}`,
			Data: fetchtest.Tar(t),
		},
	})

	spec, err := fetch.ParseSpec(acmeLib + "@1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	got, err := hub.Client().Claims(context.Background(), spec)
	if err != nil || len(got.Properties) != 1 {
		t.Fatal(err)
	}
}

func TestClaimsComeFromTheHub(t *testing.T) {
	t.Parallel()

	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		"1.0.0": {
			Time:   clock(),
			Claims: `{"properties":[{"name":"safe","status":"proved","says":"no overflow"}],"holes":1}`,
			Data:   fetchtest.Tar(t),
		},
	})

	spec, err := fetch.ParseSpec(acmeLib + "@1.0.0")
	if err != nil {
		t.Fatal(err)
	}

	got, err := hub.Client().Claims(context.Background(), spec)
	if err != nil || got.Holes != 1 || len(got.Properties) != 1 ||
		got.Properties[0].Says != "no overflow" {
		t.Fatalf("%+v %v", got, err)
	}
}

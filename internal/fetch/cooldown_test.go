package fetch_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

const v110 = "1.1.0"

func clock() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) }

func timedHub(t *testing.T) *fetch.Client {
	t.Helper()

	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		"1.0.0": {
			Time:   clock().Add(-200 * time.Hour),
			Claims: `{}`,
			Data:   fetchtest.TarWith(t, "module a\n"),
		},
		v110: {
			Time:   clock().Add(-5 * time.Hour),
			Claims: `{}`,
			Data:   fetchtest.TarWith(t, "module b\n"),
		},
	})

	client := hub.Client()
	client.Now = clock
	client.Cooldown = 72 * time.Hour

	return client
}

func TestAddHoldsBackAFreshVersionAndSaysSo(t *testing.T) {
	t.Parallel()

	client := timedHub(t)

	res, err := client.Add(context.Background(), t.TempDir(), acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	if res.Version != v100 || !strings.Contains(res.Note, "1.1.0 was published 5 hours ago") ||
		!strings.Contains(
			res.Note,
			"72 hour cooldown",
		) || !strings.Contains(res.Note, "rtly add acme/lib@1.1.0") ||
		strings.Contains(res.Note, "\n") {
		t.Fatalf("%+v", res)
	}
}

func TestAddExactVersionBypassesTheCooldown(t *testing.T) {
	t.Parallel()

	client := timedHub(t)

	res, err := client.Add(context.Background(), t.TempDir(), acmeLib+"@1.1.0")
	if err != nil || res.Version != v110 || res.Note != "" {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestAddTakesTheNewestOnceItIsOldEnough(t *testing.T) {
	t.Parallel()

	client := timedHub(t)
	client.Now = func() time.Time { return clock().Add(100 * time.Hour) }

	res, err := client.Add(context.Background(), t.TempDir(), acmeLib)
	if err != nil || res.Version != v110 || res.Note != "" {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestZeroCooldownTakesTheNewest(t *testing.T) {
	t.Parallel()

	client := timedHub(t)
	client.Cooldown = 0

	res, err := client.Add(context.Background(), t.TempDir(), acmeLib)
	if err != nil || res.Version != v110 {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestAddRefusesWhenEveryVersionIsFresh(t *testing.T) {
	t.Parallel()

	client := timedHub(t)
	client.Now = func() time.Time { return clock().Add(-190 * time.Hour) }

	_, err := client.Add(context.Background(), t.TempDir(), acmeLib)
	if !errors.Is(err, fetch.ErrRefused) ||
		!strings.HasPrefix(err.Error(), "rtly add acme/lib@1.1.0") {
		t.Fatalf("%v", err)
	}
}

func TestResolveReportsTheHeldVersion(t *testing.T) {
	t.Parallel()

	client := timedHub(t)

	spec, err := fetch.ParseSpec(acmeLib)
	if err != nil {
		t.Fatal(err)
	}

	pick, err := client.Resolve(context.Background(), t.TempDir(), spec)
	if err != nil || pick.Version != v100 || pick.Note == "" {
		t.Fatalf("%+v %v", pick, err)
	}
}

func TestCooldownForReadsConfigAndFlag(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	got, err := fetch.CooldownFor(dir, -1)
	if err != nil || got != 72*time.Hour {
		t.Fatalf("%v %v", got, err)
	}

	got, err = fetch.CooldownFor(dir, 0)
	if err != nil || got != 0 {
		t.Fatalf("%v %v", got, err)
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

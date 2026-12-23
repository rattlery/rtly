package fetch_test

import (
	"context"
	"testing"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestFixForPicksAVersionWithoutTheAdvisory(t *testing.T) {
	t.Parallel()

	hub := fetchtest.New(t, "acme", "lib", map[string][]byte{
		v100: fetchtest.TarWith(t, "a\n"), "1.1.0": fetchtest.TarWith(t, "b\n"),
	})

	hub.Advisories = `{"advisories":[{"id":"A1","name":"acme/lib","versions":["1.0.0"]}]}`

	fix, affected, err := hub.Client().
		FixFor(context.Background(), "github.com/acme/lib", "1.0.0", "")
	if err != nil || !affected || fix != "1.1.0" {
		t.Fatal(fix, affected, err)
	}

	fix, affected, err = hub.Client().
		FixFor(context.Background(), "github.com/acme/lib", "1.0.0", "=1.0.0")
	if err != nil || !affected || fix != "" {
		t.Fatal(fix, affected, err)
	}

	_, affected, err = hub.Client().FixFor(context.Background(), "github.com/acme/lib", "1.1.0", "")
	if err != nil || affected {
		t.Fatal(affected, err)
	}
}

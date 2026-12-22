package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/fetch/fetchtest"
)

func TestPrintNoticesWarnsAboutAnAdvisedVersion(t *testing.T) {
	t.Parallel()

	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: "", Data: fetchtest.Tar(t)},
	})
	hub.Advisories = `{"advisories":[{"id":"RTLY-1","name":"acme/lib","severity":"high",` +
		`"summary":"leaks the token","versions":["1.0.0"]}]}`

	var out bytes.Buffer

	printNotices(
		context.Background(),
		env{
			stdin:      nil,
			stdout:     &out,
			errlog:     nil,
			progress:   nil,
			client:     nil,
			canPublish: false,
			reply:      nil,
		},
		hub.Client(),
		libName,
		ver100,
	)

	want := "Warning: acme/lib 1.0.0 is advisory RTLY-1 (high): leaks the token\n"
	if out.String() != want {
		t.Fatalf("got %q", out.String())
	}
}

func TestPrintNoticesSaysWhenNoticesCannotBeRead(t *testing.T) {
	t.Parallel()

	hub := fetchtest.NewWith(t, "acme", "lib", map[string]fetchtest.Release{
		ver100: {Time: time.Time{}, Claims: "", Data: fetchtest.Tar(t)},
	})
	hub.Advisories = "not json"

	var out bytes.Buffer

	printNotices(
		context.Background(),
		env{
			stdin:      nil,
			stdout:     &out,
			errlog:     nil,
			progress:   nil,
			client:     nil,
			canPublish: false,
			reply:      nil,
		},
		hub.Client(),
		libName,
		ver100,
	)

	want := "Warning: could not check acme/lib 1.0.0 for yanks and advisories. Run rtly audit to check again.\n"
	if out.String() != want {
		t.Fatalf("got %q", out.String())
	}
}

func TestTakeFlag(t *testing.T) {
	t.Parallel()

	rest, value, err := takeFlag([]string{spec, flagReason, "bad build"}, flagReason)
	if err != nil || value != "bad build" || strings.Join(rest, " ") != "a/b@1.0.0" {
		t.Fatalf("%v %q %v", rest, value, err)
	}

	_, _, err = takeFlag([]string{"a/b@1.0.0", flagReason}, flagReason)
	if err == nil {
		t.Fatal("a flag without a text must fail")
	}
}

package main

import (
	"testing"

	"github.com/rattlery/rtly/internal/fetch"
)

const widgets = "github.com/acme/widgets"

func TestAPastedAddressIsRead(t *testing.T) {
	t.Parallel()

	for _, text := range []string{
		"https://github.com/acme/widgets",
		"https://github.com/acme/widgets/",
		"https://github.com/acme/widgets.git@1.0.0",
	} {
		spec, err := fetch.ParseSpec(text)
		if err != nil || spec.Full() != widgets {
			t.Errorf("%s gives %s, %v", text, spec.Full(), err)
		}
	}
}

package main

import (
	"context"
	"errors"

	"github.com/rattlery/rtly/internal/keep"
	"github.com/rattlery/rtly/internal/say"
)

var errNotLoggedIn = errors.New("not logged in on this device: run rtly login --remember")

func whoamiCmd(_ context.Context, deps env, _ []string) error {
	entry, ok := keep.Default(deps.client.Base).Load()
	if !ok {
		return errNotLoggedIn
	}

	say.Printf(deps.stdout, "%s on %s\n", entry.Login, deps.client.Base)

	return nil
}

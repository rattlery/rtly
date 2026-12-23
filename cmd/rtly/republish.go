package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
)

const codeVersionExists = "VERSION_EXISTS"

func alreadyPublished(
	ctx context.Context,
	deps env,
	name, version string,
	archive []byte,
	err error,
) bool {
	var refused *hub.RefusedError
	if !errors.As(err, &refused) || refused.Status != http.StatusConflict ||
		refused.Code != codeVersionExists {
		return false
	}

	owner, name := lock.SplitName(name)

	client, newErr := newFetch(deps)
	if newErr != nil {
		return false
	}

	live, liveErr := client.LiveSHA256(ctx, fetch.Spec{Owner: owner, Name: name, Version: version})
	if liveErr != nil {
		return false
	}

	sum := sha256.Sum256(archive)

	return live == hex.EncodeToString(sum[:])
}

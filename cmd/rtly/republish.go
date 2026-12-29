package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/say"
)

const (
	codeVersionExists = "VERSION_EXISTS"
	hubUnchanged      = "already published, nothing changed"
)

func saysUnchanged(warning string) bool { return strings.Contains(warning, hubUnchanged) }

func acceptUnchanged(ctx context.Context, deps env, rel *release, res *hub.Published) error {
	quiet := deps
	quiet.stdout = io.Discard

	if out, ok := deps.stdout.(replyWriter); ok {
		quiet.stdout = replyWriter{Writer: io.Discard, reply: out.reply}
	}

	page := sayQueued(ctx, quiet, res.Name)
	say.Printf(deps.stdout, "%s %s is already published: nothing changed.\n", res.Name, res.Version)

	others := slices.DeleteFunc(slices.Clone(res.Warnings), saysUnchanged)
	if deps.replying() {
		logWarnings(deps, res.Warnings)
	} else {
		logWarnings(deps, others)
	}

	if rel.inCI {
		writeJobSummary(deps, os.Getenv("GITHUB_STEP_SUMMARY"), res.Name, res.Version,
			queuedAt{time.Time{}, page}, rel.claims, rel.limit.with(others), summaryUnchanged)
	}

	rel.hubWarnings = res.Warnings

	return checkReceipt(ctx, deps, rel, res, "")
}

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

	// The hub names an archive by the digest of its unpacked tar.
	sum, _, sumErr := ownerkey.ArchiveSum(archive)

	return sumErr == nil && live == sum
}

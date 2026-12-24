package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/rattlery/core/witness"
	"github.com/rattlery/rtly/internal/fetch"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/ownerkey"
	"github.com/rattlery/rtly/internal/say"
	"github.com/rattlery/rtly/internal/swap"
)

const (
	logCheckKey  = "log_check"
	logVerified  = "verified"
	logNotYet    = "not_yet"
	logFailed    = "failed"
	receiptWait  = 30 * time.Second
	receiptRetry = 10 * time.Second
	checkedLine  = "Checked: the signed public log holds exactly this upload.\n"
)

type receiptError struct {
	cause         error
	release, file string
}

func (e *receiptError) Error() string {
	return fmt.Sprintf("WARNING: the hub's answer for %s does not check out: %v. "+
		"The version was published and may be live all the same.", e.release, e.cause)
}

func (e *receiptError) Unwrap() error { return e.cause }

func (e *receiptError) fix() string {
	if e.file == "" {
		return "send the answer printed above to security@rattlery.dev"
	}

	return "send " + e.file + " to security@rattlery.dev"
}

// checkReceipt holds the hub's answer to a publish against the signed log, as rtly verify does.
func checkReceipt(
	ctx context.Context, deps env, rel *release, res *hub.Published, checked string,
) error {
	spec := lock.Moved(rel.name) + "@" + rel.version
	later := "Check it later: rtly add " + spec + " in a project, then rtly verify."

	err := fetch.ErrNotLogged
	if res.Index > 0 && !res.LogWaiting {
		err = logged(ctx, deps, rel, res.Index)
	}

	switch {
	case err == nil:
		deps.put(logCheckKey, logVerified)

		if checked != "" {
			say.Printf(deps.stdout, "%s", checked)
		}
	case errors.Is(err, fetch.ErrNotLogged):
		deps.put(logCheckKey, logNotYet)
		say.Printf(deps.stdout, "Not checked yet: the public log does not show it yet. %s\n", later)
	case errors.Is(err, fetch.ErrUnwitnessed):
		deps.put(logCheckKey, logNotYet)
		say.Printf(
			deps.stdout,
			"The check is pending: a witness has not signed the log up to this upload "+
				"yet, which usually takes seconds. %s\n",
			later,
		)
	case errors.Is(err, fetch.ErrVerify) && !errors.Is(err, witness.ErrUnmet):
		deps.put(logCheckKey, logFailed)

		return keepReceipt(deps, rel, res, &receiptError{cause: err, release: spec, file: ""})
	default:
		deps.put(logCheckKey, logNotYet)
		say.Printf(deps.stdout, "Not checked yet: %v. %s\n", err, later)
	}

	return nil
}

func logged(ctx context.Context, deps env, rel *release, index int64) error {
	spec, err := fetch.ParseSpec(lock.Moved(rel.name) + "@" + rel.version)
	if err != nil {
		return err //nolint:wrapcheck // worded by fetch
	}

	// The log holds the name the archive states, which an old one gives short.
	if rel.name != spec.Full() {
		spec.Signed = rel.name
	}

	sum, size, err := ownerkey.ArchiveSum(rel.archive)
	if err != nil {
		return err //nolint:wrapcheck // worded by ownerkey
	}

	client, err := newFetch(deps)
	if err != nil {
		return err
	}

	client.GiveUp = time.Now().Add(receiptRetry)

	ctx, cancel := context.WithTimeout(ctx, receiptWait)
	defer cancel()

	_, err = client.CheckLog(fetch.FreshUpload(ctx), "", &fetch.Want{
		Spec: spec, Version: spec.Version, SHA256: sum, Size: size, Index: index,
	})

	return err //nolint:wrapcheck // worded by fetch
}

// keepReceipt also prints the answer, since a CI runner's files are gone after the job.
func keepReceipt(
	deps env, rel *release, res *hub.Published, failed *receiptError,
) error {
	data, err := json.MarshalIndent(map[string]any{
		"problem": failed.cause.Error(), "release": failed.release, "hub": deps.client.Base,
		"archive_sha256": fmt.Sprintf("%x", sha256.Sum256(rel.archive)), "answer": res,
	}, "", "  ")
	if err != nil {
		return failed
	}

	failed.file, err = saveReceipt(data)
	if err != nil || rel.inCI {
		deps.errlog.Println(string(data))
	}

	if failed.file != "" {
		deps.put("log_check_file", failed.file)
	}

	return failed
}

func saveReceipt(data []byte) (string, error) {
	file, err := swap.Temp(".", "rtly-receipt-", swap.FilePerm)
	if err != nil {
		file, err = os.CreateTemp("", "rtly-receipt-*.json")
	}

	if err != nil {
		return "", fmt.Errorf("keep the answer: %w", err)
	}

	_, writeErr := file.Write(data)

	err = errors.Join(writeErr, file.Close())
	if err != nil {
		return "", fmt.Errorf("keep the answer: %w", err)
	}

	return file.Name(), nil
}

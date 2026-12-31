package main

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"net/http"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/claims"
	"github.com/rattlery/rtly/internal/hub"
	"github.com/rattlery/rtly/internal/login"
	"github.com/rattlery/rtly/internal/pack"
	"github.com/rattlery/rtly/internal/toolchain"
)

const (
	writeUs       = ", or write to info@rattlery.dev"
	askUs         = "write to info@rattlery.dev with the package name"
	doAbove       = "do what is said above, then run rtly publish again"
	updateRtly    = "run rtly self update, then rtly publish again"
	signElsewhere = "run rtly sign where the owner key is, then publish with --archive and --signature"
	publishLater  = "run rtly publish again later" + writeUs + " if it lasts"
)

type fixedError struct {
	error

	fix string
}

func (e fixedError) Error() string { return e.error.Error() + "\nFix: " + e.fix }

func (e fixedError) Unwrap() error { return e.error }

type publishRun struct{ ci, gitlab, archive, signed, elsewhere bool }

func (r publishRun) again() string {
	switch {
	case r.signed:
		return "run rtly pack, sign the new archive with rtly sign, then publish with --archive and --signature"
	case r.archive:
		return "run rtly pack, then publish the new files with --archive"
	default:
		return "run rtly publish again"
	}
}

func withFix(err error, run publishRun) error {
	if err == nil || errors.Is(err, errAborted) {
		return err
	}

	return fixedError{error: err, fix: publishFix(err, run)}
}

func publishFix(err error, run publishRun) string {
	var blocked blockedError

	var refused *hub.RefusedError

	var taken takenError

	var network *hub.NetworkError

	var receipt *receiptError

	switch {
	case errors.As(err, &receipt):
		return receipt.fix()
	case errors.As(err, &blocked):
		return blockedFix(blocked, run)
	case errors.As(err, &taken) && taken.fix != "":
		return taken.fix
	case errors.As(err, &refused):
		return hubFix(refused, run)
	case errors.As(err, &network):
		return networkFix(err, network, run)
	default:
		return localFix(err)
	}
}

// blockedFix names the next step itself where the one blocker is the platform, and never asks
// for a publish on a machine that cannot.
func blockedFix(blocked blockedError, run publishRun) string {
	if len(blocked) == 1 {
		if ready, ok := errors.AsType[ciReadyError](blocked); ok {
			return ready.next().told()
		}

		if errors.Is(blocked, errUnsupported) {
			return "run rtly init --ci"
		}
	}

	if len(blocked) == 1 && errors.Is(blocked, pack.ErrNoManifest) {
		if run.elsewhere {
			return "after rtly init, run rtly publish --dry-run again"
		}

		return "after rtly init, run rtly publish again"
	}

	if run.elsewhere {
		return "do what is said above, then run rtly publish --dry-run again"
	}

	return doAbove
}

func networkFix(err error, network *hub.NetworkError, run publishRun) string {
	switch {
	case network.MayHaveArrived && run.archive:
		return "if rtly info does not list that version, publish the same files again"
	case network.MayHaveArrived:
		return "if rtly info does not list that version, " + run.again()
	case errors.Is(err, context.Canceled):
		return "run rtly publish again, nothing was published"
	case network.Answered():
		return publishLater
	default:
		return "run rtly doctor, then rtly publish again"
	}
}

// loginFix is empty for an error that did not stop the login.
func loginFix(err error) string {
	switch {
	case errors.Is(err, login.ErrDenied):
		return "run rtly login --remember and enter the code on the page it names, then rtly publish again"
	case errors.Is(err, login.ErrOIDCPermission):
		return "make that change to the workflow file, then run the workflow again"
	case errors.Is(err, login.ErrGitLabToken):
		return "make that change to .gitlab-ci.yml, then run the pipeline again"
	case errors.Is(err, login.ErrReply):
		return publishLater
	case errors.Is(err, context.Canceled):
		return "run rtly publish again, nothing was published"
	default:
		return ""
	}
}

func localFix(err error) string {
	if ready, ok := errors.AsType[ciReadyError](err); ok {
		return ready.next().told()
	}

	if fix := loginFix(err); fix != "" {
		return fix
	}

	switch {
	case errors.Is(err, toolchain.ErrVerify):
		return publishLater
	case errors.Is(err, errUnsupported):
		return "publish from CI instead: rtly init --ci writes the file"
	case errors.Is(err, claims.ErrNoBazel), errors.Is(err, claims.ErrNoPrograms):
		return "install what is named above, then run rtly publish again"
	case errors.Is(err, fs.ErrNotExist):
		return "check the file path, or make the files again with rtly pack"
	default:
		return cmp.Or(toolchainFix(err), "correct what is named above, then run rtly publish again")
	}
}

// toolchainFix is empty for an error that a toolchain would not end.
func toolchainFix(err error) string {
	if _, ok := errors.AsType[noCompilerError](err); ok {
		return "do what is said above, then run rtly publish again"
	}

	lacking := errors.Is(err, claims.ErrNoToolchain) || errors.Is(err, toolchain.ErrNoWorkspace) ||
		errors.Is(err, claims.ErrNoAntt)

	switch {
	case lacking && agent.LocalCompiler():
		return claims.SetOwn + ", then run rtly publish again"
	case errors.Is(err, claims.ErrNoToolchain), errors.Is(err, toolchain.ErrNoWorkspace):
		return "run rtly toolchain install, then rtly publish again"
	case errors.Is(err, claims.ErrNoAntt):
		return "run rtly toolchain install and the export line above, then rtly publish again"
	default:
		return ""
	}
}

func hubFix(refused *hub.RefusedError, run publishRun) string {
	byCode := map[string]string{
		codeVersionExists:   "run rtly bump patch, then " + run.again(),
		codeKeyRequired:     signElsewhere,
		codeBadSignature:    signElsewhere,
		"CLAIMS_INVALID":    "run rtly self update, then " + run.again(),
		"SOURCE_HASH":       "run rtly self update, then " + run.again(),
		"BAD_MULTIPART":     updateRtly,
		"NOT_GZIP":          "run rtly self update, then " + run.again(),
		"MANIFEST_INVALID":  "run rtly self update, then " + run.again(),
		"MANIFEST_MISMATCH": "run rtly self update, then " + run.again(),
		"VERSION_BUILD_METADATA": "remove the + and what follows it from the version in " +
			"rattlery.json, then " + run.again(),
		"CLAIMS_TOO_LARGE": "split the package so each part claims less" + writeUs,
		"REPO_MISMATCH":    "publish from the repository that published this package before" + writeUs,
		"OWNER_UNVERIFIED": askUs,
		"OWNER_CHANGED":    askUs,
		"QUARANTINED":      askUs,
		"PUBLISH_LIMITED": "publish from a listed workflow, or change Who may publish " +
			"at https://rattlery.dev/account#sources, then run it again",
	}
	if fix, ok := byCode[refused.Code]; ok {
		return fix
	}

	return statusFix(refused.Status, run)
}

func statusFix(status int, run publishRun) string {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return deniedFix(status, run)
	}

	switch {
	case status == http.StatusOK:
		return doAbove
	case status == http.StatusRequestEntityTooLarge:
		return "leave files out of the package, check with rtly publish --dry-run" + writeUs
	case status == http.StatusRequestTimeout:
		return "run rtly publish again, on a faster connection if you can"
	case hub.Busy(status), status >= http.StatusInternalServerError:
		return publishLater
	default:
		return "change what is named above, then run rtly publish again" + writeUs
	}
}

func deniedFix(status int, run publishRun) string {
	switch {
	case run.gitlab:
		return "make the owner in rattlery.json the owner of this project, keep the id_tokens entry " +
			"RATTLERY_ID_TOKEN on the job, then run the pipeline again"
	case run.ci:
		return "make the owner in rattlery.json the owner of this repository, keep " +
			"\"permissions: id-token: write\" on the job, then run the workflow again"
	case status == http.StatusUnauthorized:
		return "run rtly login --remember, then rtly publish again"
	default:
		return "run rtly login --remember, or use an owner in rattlery.json that you may publish for, " +
			"then " + run.again()
	}
}

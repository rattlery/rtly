package fetch

import (
	"errors"
	"fmt"

	"github.com/rattlery/rtly/internal/config"
	"github.com/rattlery/rtly/internal/lock"
	"github.com/rattlery/rtly/internal/swap"
)

type failure struct {
	kind error
	msg  string
}

func (f *failure) Error() string { return f.msg }

func (f *failure) Unwrap() error { return f.kind }

func Fail(kind error, msg string) error { return &failure{kind: kind, msg: msg} }

func LockProblem(err error) error {
	if errors.Is(err, swap.ErrUTF16) {
		return Fail(ErrRefused, err.Error())
	}

	if errors.Is(err, lock.ErrFormat) && !errors.Is(err, lock.ErrNewer) {
		cfg, cfgErr := config.Load(".")
		if cfgErr == nil && cfg.Dependencies != nil {
			return Fail(
				ErrRefused,
				fmt.Sprintf("%v: run rtly lock to rebuild it from rtly.toml", err),
			)
		}

		return Fail(ErrRefused, fmt.Sprintf("%v: fix it, or delete it and run rtly add again", err))
	}

	return Fail(ErrRefused, err.Error())
}

var (
	ErrRefused = errors.New("refused by the hub")
	ErrVerify  = errors.New("verification failed")
	ErrNetwork = errors.New("network error")
	ErrUsage   = errors.New("bad package spec")

	ErrNotInstalled = errors.New("package not installed")
	ErrNotLogged    = errors.New("is beyond the checkpoint")
	ErrUnwitnessed  = errors.New("the witness has not signed up to it")
)

type unwitnessed struct{ error }

func (u unwitnessed) Unwrap() error { return u.error }

func (unwitnessed) Is(target error) bool { return target == ErrUnwitnessed }

const (
	ExitOK      = 0
	ExitRefused = 1
	ExitUsage   = 2
	ExitVerify  = 3
	ExitNetwork = 4

	ExitNotInstalled = 6
)

func ExitCode(err error) int {
	switch {
	case err == nil:
		return ExitOK
	case errors.Is(err, ErrUsage):
		return ExitUsage
	case errors.Is(err, ErrVerify):
		return ExitVerify
	case errors.Is(err, ErrNetwork):
		return ExitNetwork
	case errors.Is(err, ErrNotInstalled):
		return ExitNotInstalled
	default:
		return ExitRefused
	}
}

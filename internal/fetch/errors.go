package fetch

import "errors"

var (
	ErrRefused = errors.New("refused by the hub")
	ErrVerify  = errors.New("verification failed")
	ErrNetwork = errors.New("network error")
	ErrUsage   = errors.New("bad package spec")
)

const (
	ExitOK      = 0
	ExitRefused = 1
	ExitUsage   = 2
	ExitVerify  = 3
	ExitNetwork = 4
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
	default:
		return ExitRefused
	}
}

package claims

import (
	"errors"
	"path/filepath"
	"slices"
)

// NoToolchain tells that err is only about a missing toolchain, which rtly can fetch. A project
// whose own override holds no compiler is not such a case.
func NoToolchain(err error) bool {
	var own noToolchainError

	return (errors.Is(err, ErrNoToolchain) || errors.Is(err, ErrNoAntt)) && !errors.As(err, &own)
}

// Lacking tells that a missing toolchain is what stops dir from being proved.
func Lacking(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil || isToolchain(abs) {
		return false
	}

	blockers := Check(dir).Blockers
	if slices.ContainsFunc(blockers, func(blocker error) bool { return !NoToolchain(blocker) }) {
		return false
	}

	_, err = Toolchain(dir)

	return NoToolchain(err) || len(blockers) > 0
}

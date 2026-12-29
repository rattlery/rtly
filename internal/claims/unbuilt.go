package claims

import (
	"os/exec"

	"github.com/rattlery/rtly/internal/agent"
)

type pathOnlyError struct{ cause error }

func (e pathOnlyError) Error() string {
	said := "rtly builds Bazel projects with a built rattle module, not with the rattle or antt on " +
		"your PATH: set RATTLE_HOME to the folder that holds your build"
	if !agent.LocalCompiler() {
		said += ", or run rtly toolchain install"
	}

	if e.cause == nil {
		return said
	}

	return e.cause.Error() + ", and " + said
}

func (pathOnlyError) Unwrap() error { return ErrNoToolchain }

// PathOnly is why Bazel work finds no compiler although one is on PATH, or nil.
func PathOnly() error {
	found := func(name string) bool {
		_, err := exec.LookPath(name)

		return err == nil
	}
	if OwnRattle() != "" || !found("rattle") && !found(tool) {
		return nil
	}

	return pathOnlyError{cause: nil}
}

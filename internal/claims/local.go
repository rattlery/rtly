package claims

import (
	"os"
	"os/exec"

	"github.com/rattlery/rtly/internal/agent"
	"github.com/rattlery/rtly/internal/toolchain"
)

// SetOwn is the way to a compiler while rtly is set to use only the user's own.
const SetOwn = "set RATTLE_HOME to your Rattle build, made as https://rattlery.dev/toolchain says"

type noOwnError struct{}

func (noOwnError) Error() string {
	if agent.DownloadCompiler() {
		return toolchain.OwnOnly
	}

	return "no compiler of your own was found: " + SetOwn
}

func (noOwnError) Unwrap() error { return ErrNoToolchain }

// ErrNoOwn is ErrNoToolchain while only the user's own compiler may be used.
var ErrNoOwn error = noOwnError{}

func ownBuiltAntt() (string, error) {
	_, antt := toolchain.OwnPrograms(os.Getenv("RATTLE_HOME"))
	if antt == "" {
		return "", ErrNoOwn
	}

	return exec.LookPath(antt) //nolint:wrapcheck // found a line above
}

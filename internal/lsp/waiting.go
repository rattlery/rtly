package lsp

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
)

const closeCancelsEnv = "RTLY_CANCEL_ON_STDIN_CLOSE"

// ErrStoppedWaiting is a write given up before it began.
var ErrStoppedWaiting = errors.New("cancelled while waiting for another rtly, nothing was changed")

// What the server writes to the stdin of such an rtly. Its end counts as the first.
const (
	orderGiveUp = "w"
	orderStop   = "s"
)

// UntilStdinCloses is for the rtly a server starts to write. The context it gives is only for what
// may still be given up, and ends when the server cancels or closes stdin. stop, which ends ctx, is
// called when the server says to stop. The command reads nothing.
func UntilStdinCloses(
	ctx context.Context, stop context.CancelFunc, stdin io.Reader,
) (context.Context, io.Reader) {
	if os.Getenv(closeCancelsEnv) == "" {
		return ctx, stdin
	}

	_ = os.Unsetenv(closeCancelsEnv) //nolint:errcheck // a fixed name

	waiting, giveUp := context.WithCancel(ctx)

	go obey(stdin, giveUp, stop)

	return waiting, strings.NewReader("")
}

func obey(stdin io.Reader, giveUp, stop context.CancelFunc) {
	defer giveUp()

	word := make([]byte, 1)

	for {
		count, err := stdin.Read(word)
		if count > 0 {
			giveUp()

			if string(word) == orderStop {
				stop()

				return
			}
		}

		if err != nil {
			return
		}
	}
}

package hub_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/rattlery/rtly/internal/hub"
)

var errInterrupt = errors.New("interrupt signal received")

func TestAStoppedWriteSaysYouStoppedIt(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancelCause(context.Background())

	time.AfterFunc(100*time.Millisecond, func() { cancel(errInterrupt) })

	client := &hub.Client{Base: hanging(t).URL, HTTP: http.DefaultClient}

	_, err := client.Yank(ctx, "p", "github.com/a/b", "1.0.0", "")
	if !lost(t, err, "(you stopped it): the change may have been made").MayHaveArrived {
		t.Error("not marked as possibly arrived")
	}
}

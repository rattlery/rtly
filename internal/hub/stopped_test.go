package hub_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

var errInterrupt = errors.New("interrupt signal received")

func TestAStoppedWriteSaysYouStoppedIt(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancelCause(context.Background())

	client := answering(t, func(_ http.ResponseWriter, req *http.Request) {
		drain(t, req.Body)
		cancel(errInterrupt)
		<-req.Context().Done()
	})

	_, err := client.Yank(ctx, "p", "github.com/a/b", "1.0.0", "")
	if !lost(t, err, "(you stopped it): the change may have been made").MayHaveArrived {
		t.Error("not marked as possibly arrived")
	}
}
